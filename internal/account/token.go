package account

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
)

// TokenPrefix starts every API token, so a leaked token is easy to recognize
// and to search for.
const TokenPrefix = "shadetree_"

// Token layout: TokenPrefix, the public ID, an underscore, and the secret,
// each part in lowercase hexadecimal. The public ID names the token in lists,
// logs, and revocation; only the secret proves it.
const (
	publicIDBytes = 8
	secretBytes   = 32
	publicIDLen   = 2 * publicIDBytes
	secretLen     = 2 * secretBytes
	tokenLen      = len(TokenPrefix) + publicIDLen + 1 + secretLen
)

// newToken returns a token's public ID and secret, read from random.
func newToken(random io.Reader) (publicID, secret string, err error) {
	buf := make([]byte, publicIDBytes+secretBytes)
	if _, err := io.ReadFull(random, buf); err != nil {
		return "", "", fmt.Errorf("read random bytes: %w", err)
	}
	return hex.EncodeToString(buf[:publicIDBytes]), hex.EncodeToString(buf[publicIDBytes:]), nil
}

// formatToken joins a public ID and secret into the token a client presents.
func formatToken(publicID, secret string) string {
	return TokenPrefix + publicID + "_" + secret
}

// parseToken splits a presented token into its public ID and secret. It
// reports false for anything that is not exactly the token layout, so a
// malformed token never reaches the database.
func parseToken(token string) (publicID, secret string, ok bool) {
	if len(token) != tokenLen || !strings.HasPrefix(token, TokenPrefix) {
		return "", "", false
	}
	rest := token[len(TokenPrefix):]
	if rest[publicIDLen] != '_' {
		return "", "", false
	}
	publicID, secret = rest[:publicIDLen], rest[publicIDLen+1:]
	if !isLowerHex(publicID) || !isLowerHex(secret) {
		return "", "", false
	}
	return publicID, secret, true
}

// isPublicID reports whether s has the form of a token's public ID.
func isPublicID(s string) bool {
	return len(s) == publicIDLen && isLowerHex(s)
}

func isLowerHex(s string) bool {
	for _, c := range []byte(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// hashSecret is what auth_tokens.secret_hash stores. The secret holds 256
// random bits, so a fast hash is enough: there is nothing to guess.
func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// secretMatches compares a presented secret with a stored hash in constant
// time, so the comparison's duration reveals nothing about the hash.
func secretMatches(secret string, hash []byte) bool {
	return subtle.ConstantTimeCompare(hashSecret(secret), hash) == 1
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

// RevokeAll revokes every token that is not already revoked and ends every
// session and unused password link, for use after restoring a backup, and
// returns how many tokens and sessions it ended.
func (s *Service) RevokeAll(ctx context.Context) (Ended, error) {
	var ended Ended
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		if ended.Tokens, err = revokeTokens(ctx, tx, revokeEvery, "revoke-all"); err != nil {
			return err
		}
		ended.Sessions, err = endUserAccess(ctx, tx, 0, s.now())
		return err
	})
	if err != nil {
		return Ended{}, err
	}
	return ended, nil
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
