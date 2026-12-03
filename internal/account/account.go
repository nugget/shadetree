// Package account manages Shadetree's users, their API tokens, and their
// browser sign-in, and authenticates the tokens that API clients present
// and the sessions that browsers hold.
//
// # Users
//
// A user has a unique username of 1 to 32 characters: a lowercase letter, then
// lowercase letters, digits, underscores, or hyphens. Users are disabled,
// never deleted. Disabling a user also revokes every token they hold and
// ends their sessions.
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
// # Browser sign-in
//
// A user signs in with a password, which only an administrator's
// single-use link can set: [Service.CreatePasswordLink] issues one, and
// [Service.SetPassword] uses it. There is no other way to set or reset one.
// Passwords are stored only as Argon2id hashes, and [CheckPassword] holds
// the rules. [Service.SignIn] starts a session, a 256-bit random secret
// stored only as its SHA-256 hash, which [Service.Session] authenticates
// and [Service.EndSession] ends. Setting a password ends every session the
// user had.
//
// # Audit
//
// Every change to a user or a token writes a row to the events table in the
// same transaction: user_added, user_disabled, token_created, token_revoked,
// password_link_created, and password_set, with the details in its data.
// Sessions keep their own record of when they started, were last used, and
// ended. Events never hold a secret or a password.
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

// MaxUsernameLength is the longest username, in bytes, that
// [Service.AddUser] accepts.
const MaxUsernameLength = 32

// usernamePattern is the form [Service.AddUser] accepts.
var usernamePattern = regexp.MustCompile(fmt.Sprintf(`^[a-z][a-z0-9_-]{0,%d}$`, MaxUsernameLength-1))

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

// Principal is who a request authenticates: the user, and the API token
// when the request presented one. A browser's session leaves the token
// fields zero.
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
	// CheapHashes, for tests alone, hashes new passwords at Argon2id's
	// least cost, which is easy to crack, so that tests that set passwords
	// don't each spend 64 MiB and most of a second. Every hash records its
	// own cost, so either kind verifies.
	CheapHashes bool
}

// Service reads and changes users and tokens in a Shadetree database. It
// holds no state beyond its pool, clock, and randomness, so it is safe for
// concurrent use when they are. Its errors never carry the connection's user,
// database, or host; see [database.Redact].
type Service struct {
	db     *pgxpool.Pool
	now    func() time.Time
	random io.Reader
	// hashing holds a token for each password hash in progress; see
	// [maxConcurrentHashes].
	hashing chan struct{}
	// hashParams is the cost of new password hashes.
	hashParams argonParams
}

// New returns a Service for db, which must be non-nil and migrated. The
// caller keeps ownership of db.
func New(db *pgxpool.Pool, opts Options) *Service {
	s := &Service{db: db, now: opts.Now, random: opts.Random, hashing: make(chan struct{}, maxConcurrentHashes),
		hashParams: newHashParams}
	if opts.CheapHashes {
		s.hashParams = cheapHashParams
	}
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

// Ended counts what revoking a user's access ended.
type Ended struct {
	Tokens   int64
	Sessions int64
}

// DisableUser disables an active user, revokes every token they hold, and
// ends their sessions and unused password links. It returns how many
// tokens and sessions it ended. Disabling a user who is already disabled
// changes nothing and returns zero counts. An unknown username is an error
// wrapping [ErrNotFound].
func (s *Service) DisableUser(ctx context.Context, username string) (Ended, error) {
	var ended Ended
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
		if ended.Tokens, err = revokeTokens(ctx, tx, revokeByUser, "user disabled", id); err != nil {
			return err
		}
		if ended.Sessions, err = endUserAccess(ctx, tx, id, s.now()); err != nil {
			return err
		}
		return writeEvent(ctx, tx, "users", id, "user_disabled", map[string]any{"username": username,
			"tokens_revoked": ended.Tokens, "sessions_ended": ended.Sessions})
	})
	if err != nil {
		return Ended{}, err
	}
	return ended, nil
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
