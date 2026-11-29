// Package account manages Shadetree's users and their API tokens, and
// authenticates the tokens that API clients present.
//
// # Users
//
// A user has a unique username of 1 to 32 characters: a lowercase letter, then
// lowercase letters, digits, underscores, or hyphens. Users are disabled,
// never deleted. Disabling a user also revokes every token they hold.
//
// # Tokens
//
// [Service.CreateToken] issues a token for a user and returns it once. The
// token is [TokenPrefix], a 16-character hexadecimal public ID, an
// underscore, and a 64-character hexadecimal secret of 256 random bits. Only
// the secret's SHA-256 hash is stored. The public ID names the token in
// lists, logs, and revocation, so it is safe to show. Every token expires,
// between [MinTokenLifetime] and [MaxTokenLifetime] after it is issued, and
// can be revoked sooner.
//
// [Service.Authenticate] accepts a token only when its secret matches, it is
// neither expired nor revoked, and its user is not disabled. Every refusal
// wraps [ErrInvalidToken], so a caller can answer them all alike; the wrapped
// text names the reason for logs and never includes the secret.
//
// # Audit
//
// Every change writes a row to the events table in the same transaction:
// user_added, user_disabled, token_created, and token_revoked, with the
// details in its data. Events never hold a secret.
package account

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
)

// Token lifetimes. CreateToken refuses a lifetime outside these bounds.
const (
	// DefaultTokenLifetime is the lifetime a caller uses when the operator
	// names none.
	DefaultTokenLifetime = 90 * 24 * time.Hour
	// MinTokenLifetime is the shortest lifetime CreateToken accepts.
	MinTokenLifetime = time.Hour
	// MaxTokenLifetime is the longest lifetime CreateToken accepts, so no
	// token outlives a year and a day.
	MaxTokenLifetime = 366 * 24 * time.Hour
)

// Errors that callers can test for with [errors.Is]. Each is returned
// wrapped with details.
var (
	// ErrInvalidToken wraps every reason [Service.Authenticate] refuses a
	// token: malformed, unknown, wrong secret, revoked, expired, or a
	// disabled user.
	ErrInvalidToken = errors.New("invalid token")
	// ErrNotFound reports a username or token public ID that does not exist.
	ErrNotFound = errors.New("not found")
	// ErrExists reports a username that is already taken.
	ErrExists = errors.New("already exists")
	// ErrUserDisabled reports an operation that needs an active user, such as
	// issuing a token, on a disabled one.
	ErrUserDisabled = errors.New("user is disabled")
)

// usernamePattern is the form [Service.AddUser] accepts.
var usernamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// maxNameRunes bounds display names and token names.
const maxNameRunes = 100

// touchInterval is how stale last_used_at must be before Authenticate
// updates it, so a busy client does not write a row on every request.
const touchInterval = time.Minute

// User is one account.
type User struct {
	ID          int64
	Username    string
	DisplayName string
	Admin       bool
	CreatedAt   time.Time
	// DisabledAt is when the user was disabled, or nil for an active user.
	DisabledAt *time.Time
}

// Token describes an issued token without its secret.
type Token struct {
	PublicID  string
	Username  string
	Name      string
	CreatedAt time.Time
	ExpiresAt time.Time
	// LastUsedAt is when the token last authenticated, to within a minute,
	// or nil if it never has.
	LastUsedAt *time.Time
	// RevokedAt is when the token was revoked, or nil.
	RevokedAt *time.Time
}

// Issued is a newly created token. Token is the only copy of the secret.
type Issued struct {
	Token     string
	PublicID  string
	ExpiresAt time.Time
}

// Principal is who a valid token authenticates: the user and the token.
type Principal struct {
	UserID         int64
	Username       string
	DisplayName    string
	Admin          bool
	TokenPublicID  string
	TokenName      string
	TokenCreatedAt time.Time
	TokenExpiresAt time.Time
}

// Options supplies a [Service]'s clock and randomness. A zero field uses
// [time.Now] or [crypto/rand.Reader].
type Options struct {
	Now    func() time.Time
	Random io.Reader
}

// Service reads and changes users and tokens in a Shadetree database. It
// holds no state beyond its pool, clock, and randomness, so it is safe for
// concurrent use when they are. Its errors never carry the connection's user,
// database, or host; see [database.Redact].
type Service struct {
	db     *pgxpool.Pool
	now    func() time.Time
	random io.Reader
}

// New returns a Service for db, which must be non-nil and migrated. The
// caller keeps ownership of db.
func New(db *pgxpool.Pool, opts Options) *Service {
	s := &Service{db: db, now: opts.Now, random: opts.Random}
	if s.now == nil {
		s.now = time.Now
	}
	if s.random == nil {
		s.random = rand.Reader
	}
	return s
}

// inTx runs fn in a transaction, as [pgx.BeginTxFunc] does. Only beginning
// the transaction can open a connection, so redacting its error here covers
// every connection failure the methods that change records can see. fn's
// own errors carry their context and pass through unchanged.
func (s *Service) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.Redact(pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{}, fn))
}

// AddUser creates an active user. It returns an error wrapping [ErrExists]
// when the username is taken, and a validation error for a username or
// display name that is not allowed; displayName may be empty.
func (s *Service) AddUser(ctx context.Context, username, displayName string, admin bool) (User, error) {
	if !usernamePattern.MatchString(username) {
		return User{}, fmt.Errorf("username %s must be 1 to 32 lowercase letters, digits, underscores, or hyphens, starting with a letter", quoteUsername(username))
	}
	displayName = strings.TrimSpace(displayName)
	if err := checkName("display name", displayName, true); err != nil {
		return User{}, err
	}
	user := User{Username: username, DisplayName: displayName, Admin: admin}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO users (username, display_name, is_admin) VALUES ($1, $2, $3)
			RETURNING id, created_at`, username, displayName, admin).Scan(&user.ID, &user.CreatedAt)
		if isUniqueViolation(err) {
			return fmt.Errorf("user %s: %w", quoteUsername(username), ErrExists)
		}
		if err != nil {
			return fmt.Errorf("add user %s: %w", quoteUsername(username), database.Redact(err))
		}
		return writeEvent(ctx, tx, "users", user.ID, "user_added", map[string]any{"username": username, "admin": admin})
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}

// Users returns every user, active or disabled, in username order.
func (s *Service) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.Query(ctx, `SELECT id, username, display_name, is_admin, created_at, disabled_at
		FROM users ORDER BY username`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", database.Redact(err))
	}
	users, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (User, error) {
		var u User
		err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Admin, &u.CreatedAt, &u.DisabledAt)
		return u, err
	})
	if err != nil {
		return nil, fmt.Errorf("list users: %w", database.Redact(err))
	}
	return users, nil
}

// DisableUser disables an active user and revokes every token they hold, and
// returns how many it revoked. Disabling a user who is already disabled
// changes nothing and returns 0. An unknown username is an error wrapping
// [ErrNotFound].
func (s *Service) DisableUser(ctx context.Context, username string) (int64, error) {
	var revoked int64
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var id int64
		var disabledAt *time.Time
		err := tx.QueryRow(ctx, `SELECT id, disabled_at FROM users WHERE username = $1 FOR UPDATE`, username).Scan(&id, &disabledAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("user %s: %w", quoteUsername(username), ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("find user %s: %w", quoteUsername(username), database.Redact(err))
		}
		if disabledAt != nil {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE id = $1`, id); err != nil {
			return fmt.Errorf("disable user %s: %w", quoteUsername(username), database.Redact(err))
		}
		revoked, err = revokeTokens(ctx, tx, revokeByUser, "user disabled", id)
		if err != nil {
			return err
		}
		return writeEvent(ctx, tx, "users", id, "user_disabled", map[string]any{"username": username, "tokens_revoked": revoked})
	})
	if err != nil {
		return 0, err
	}
	return revoked, nil
}

// CreateToken issues a token for an active user, named for the operator's
// own reference, such as "laptop", that expires lifetime from now. It
// returns errors wrapping [ErrNotFound] for an unknown user and
// [ErrUserDisabled] for a disabled one, and a validation error for an empty
// or unprintable name or a lifetime outside [MinTokenLifetime] and
// [MaxTokenLifetime].
func (s *Service) CreateToken(ctx context.Context, username, name string, lifetime time.Duration) (Issued, error) {
	name = strings.TrimSpace(name)
	if err := checkName("token name", name, false); err != nil {
		return Issued{}, err
	}
	if lifetime < MinTokenLifetime || lifetime > MaxTokenLifetime {
		return Issued{}, fmt.Errorf("token lifetime %s is outside %s to %s", lifetime, MinTokenLifetime, MaxTokenLifetime)
	}
	publicID, secret, err := newToken(s.random)
	if err != nil {
		return Issued{}, fmt.Errorf("create token: %w", err)
	}
	expiresAt := s.now().Add(lifetime).UTC().Truncate(time.Second)
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		var userID int64
		var disabledAt *time.Time
		err := tx.QueryRow(ctx, `SELECT id, disabled_at FROM users WHERE username = $1 FOR SHARE`, username).Scan(&userID, &disabledAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("user %s: %w", quoteUsername(username), ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("find user %s: %w", quoteUsername(username), database.Redact(err))
		}
		if disabledAt != nil {
			return fmt.Errorf("user %s: %w", quoteUsername(username), ErrUserDisabled)
		}
		var tokenID int64
		if err := tx.QueryRow(ctx, `INSERT INTO auth_tokens (user_id, public_id, secret_hash, name, expires_at)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`, userID, publicID, hashSecret(secret), name, expiresAt).Scan(&tokenID); err != nil {
			return fmt.Errorf("create token: %w", database.Redact(err))
		}
		return writeEvent(ctx, tx, "auth_tokens", tokenID, "token_created", map[string]any{
			"username": username, "public_id": publicID, "name": name, "expires_at": expiresAt,
		})
	})
	if err != nil {
		return Issued{}, err
	}
	return Issued{Token: formatToken(publicID, secret), PublicID: publicID, ExpiresAt: expiresAt}, nil
}

// Tokens describes the tokens of one user, or of every user when username is
// empty, oldest first, including expired and revoked ones. A username that
// does not exist is an error wrapping [ErrNotFound].
func (s *Service) Tokens(ctx context.Context, username string) ([]Token, error) {
	if username != "" {
		var exists bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE username = $1)`, username).Scan(&exists); err != nil {
			return nil, fmt.Errorf("find user %s: %w", quoteUsername(username), database.Redact(err))
		}
		if !exists {
			return nil, fmt.Errorf("user %s: %w", quoteUsername(username), ErrNotFound)
		}
	}
	rows, err := s.db.Query(ctx, `SELECT t.public_id, u.username, t.name, t.created_at, t.expires_at, t.last_used_at, t.revoked_at
		FROM auth_tokens t JOIN users u ON u.id = t.user_id
		WHERE $1 = '' OR u.username = $1
		ORDER BY t.created_at, t.id`, username)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", database.Redact(err))
	}
	tokens, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Token, error) {
		var t Token
		err := row.Scan(&t.PublicID, &t.Username, &t.Name, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt)
		return t, err
	})
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", database.Redact(err))
	}
	return tokens, nil
}

// RevokeToken revokes a token named by its public ID, as [Service.Tokens]
// reports it, or by the whole token, so an operator holding a leaked token
// can revoke it as it is. It returns the public ID it revoked. Revoking a
// token that is already revoked changes nothing. An argument that is
// neither, or a public ID that does not exist, is an error wrapping
// [ErrNotFound]. No error repeats an argument that is not a public ID, since
// it may hold a secret.
func (s *Service) RevokeToken(ctx context.Context, token string) (string, error) {
	publicID := token
	if id, _, ok := parseToken(token); ok {
		publicID = id
	}
	if !isPublicID(publicID) {
		return "", fmt.Errorf("a token ID is the 16 lowercase hexadecimal characters that token list shows: %w", ErrNotFound)
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_tokens WHERE public_id = $1)`, publicID).Scan(&exists); err != nil {
			return fmt.Errorf("find token %s: %w", publicID, database.Redact(err))
		}
		if !exists {
			return fmt.Errorf("token %s: %w", publicID, ErrNotFound)
		}
		_, err := revokeTokens(ctx, tx, revokeByPublicID, "revoked", publicID)
		return err
	})
	if err != nil {
		return "", err
	}
	return publicID, nil
}

// RevokeAllTokens revokes every token that is not already revoked, for use
// after restoring a backup, and returns how many it revoked.
func (s *Service) RevokeAllTokens(ctx context.Context) (int64, error) {
	var revoked int64
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		revoked, err = revokeTokens(ctx, tx, revokeEvery, "revoke-all")
		return err
	})
	if err != nil {
		return 0, err
	}
	return revoked, nil
}

// Authenticate returns who token authenticates. Every refusal is an error
// wrapping [ErrInvalidToken] whose text names the reason but not the secret.
// A failed query is a different error, so a database outage is never
// mistaken for a bad token. A successful call records the time of use, at
// most once a minute per token.
func (s *Service) Authenticate(ctx context.Context, token string) (Principal, error) {
	publicID, secret, ok := parseToken(token)
	if !ok {
		return Principal{}, fmt.Errorf("%w: malformed", ErrInvalidToken)
	}
	var (
		p          Principal
		tokenID    int64
		hash       []byte
		revokedAt  *time.Time
		disabledAt *time.Time
	)
	err := s.db.QueryRow(ctx, `SELECT t.id, t.secret_hash, t.name, t.created_at, t.expires_at, t.revoked_at,
			u.id, u.username, u.display_name, u.is_admin, u.disabled_at
		FROM auth_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.public_id = $1`, publicID).Scan(&tokenID, &hash, &p.TokenName, &p.TokenCreatedAt, &p.TokenExpiresAt, &revokedAt,
		&p.UserID, &p.Username, &p.DisplayName, &p.Admin, &disabledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// Compare anyway, so an unknown ID takes as long as a wrong secret.
		secretMatches(secret, unknownTokenHash)
		return Principal{}, fmt.Errorf("%w: unknown token %s", ErrInvalidToken, publicID)
	}
	if err != nil {
		return Principal{}, fmt.Errorf("look up token %s: %w", publicID, database.Redact(err))
	}
	now := s.now()
	switch {
	case !secretMatches(secret, hash):
		return Principal{}, fmt.Errorf("%w: wrong secret for token %s", ErrInvalidToken, publicID)
	case revokedAt != nil:
		return Principal{}, fmt.Errorf("%w: token %s is revoked", ErrInvalidToken, publicID)
	case !now.Before(p.TokenExpiresAt):
		return Principal{}, fmt.Errorf("%w: token %s expired", ErrInvalidToken, publicID)
	case disabledAt != nil:
		return Principal{}, fmt.Errorf("%w: user %s is disabled", ErrInvalidToken, p.Username)
	}
	if _, err := s.db.Exec(ctx, `UPDATE auth_tokens SET last_used_at = $2
		WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < $3)`, tokenID, now, now.Add(-touchInterval)); err != nil {
		return Principal{}, fmt.Errorf("record use of token %s: %w", publicID, database.Redact(err))
	}
	p.TokenPublicID = publicID
	return p, nil
}

// unknownTokenHash stands in for a stored hash when a public ID is unknown.
var unknownTokenHash = hashSecret(strings.Repeat("0", secretLen))

// Queries for revokeTokens. Each revokes the matching tokens that are not
// revoked yet and returns their IDs and public IDs.
const (
	revokeByUser = `UPDATE auth_tokens SET revoked_at = now()
		WHERE revoked_at IS NULL AND user_id = $1 RETURNING id, public_id`
	revokeByPublicID = `UPDATE auth_tokens SET revoked_at = now()
		WHERE revoked_at IS NULL AND public_id = $1 RETURNING id, public_id`
	revokeEvery = `UPDATE auth_tokens SET revoked_at = now()
		WHERE revoked_at IS NULL RETURNING id, public_id`
)

// revokeTokens runs one of the revoke queries above with args, writes a
// token_revoked event with note for each token it revoked, and returns how
// many that was.
func revokeTokens(ctx context.Context, tx pgx.Tx, query, note string, args ...any) (int64, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("revoke tokens: %w", database.Redact(err))
	}
	type revoked struct {
		id       int64
		publicID string
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (revoked, error) {
		var r revoked
		err := row.Scan(&r.id, &r.publicID)
		return r, err
	})
	if err != nil {
		return 0, fmt.Errorf("revoke tokens: %w", database.Redact(err))
	}
	for _, r := range list {
		if err := writeEvent(ctx, tx, "auth_tokens", r.id, "token_revoked", map[string]any{"public_id": r.publicID, "note": note}); err != nil {
			return 0, err
		}
	}
	return int64(len(list)), nil
}

// writeEvent records an administrative change. Its actor is unknown, since
// the command line runs as whoever can reach the database.
func writeEvent(ctx context.Context, tx pgx.Tx, entityType string, entityID int64, action string, data map[string]any) error {
	if _, err := tx.Exec(ctx, `INSERT INTO events (entity_type, entity_id, action, note, data)
		VALUES ($1, $2, $3, 'command line', $4)`, entityType, entityID, action, data); err != nil {
		return fmt.Errorf("record %s event: %w", action, database.Redact(err))
	}
	return nil
}

// checkName requires a display or token name to be at most maxNameRunes
// printable characters, and nonempty unless optional.
func checkName(kind, name string, optional bool) error {
	if name == "" && !optional {
		return fmt.Errorf("%s is required", kind)
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxNameRunes {
		return fmt.Errorf("%s must be at most %d characters of valid text", kind, maxNameRunes)
	}
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return fmt.Errorf("%s must not contain control or unprintable characters", kind)
		}
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// quoteUsername quotes a username for an error message, or describes it
// without its text when it is not in the username form, since an operator
// may have pasted a token, or another secret, where a username belongs.
func quoteUsername(username string) string {
	if usernamePattern.MatchString(username) {
		return strconv.Quote(username)
	}
	return "(not a valid username)"
}
