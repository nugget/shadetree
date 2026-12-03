package account

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
)

// Session timing. A session ends [SessionLifetime] after it was last used,
// so a browser used at least once a month stays signed in.
const (
	// SessionLifetime is how long a session lasts unused.
	SessionLifetime = 30 * 24 * time.Hour
	// sessionSlide is how far behind a session's expiry may fall before a
	// use moves it, so browsing doesn't write a row for every page.
	sessionSlide = time.Hour
)

// Errors for sign-in. Each is returned wrapped with the reason, for logs;
// the wrapped text never holds a password or a secret.
var (
	// ErrSignInFailed wraps every reason [Service.SignIn] refuses: an
	// unknown username, a wrong password, a user without a password, or a
	// disabled user, so a caller can tell a person the same thing for each.
	ErrSignInFailed = errors.New("sign-in failed")
	// ErrInvalidSession wraps every reason [Service.Session] refuses a
	// session's secret: malformed, unknown, ended, expired, or a disabled
	// user.
	ErrInvalidSession = errors.New("invalid session")
)

// Started is a newly started session. Secret is the only copy of what the
// browser presents; ExpiresAt is when the session ends unless it is used.
type Started struct {
	Secret    string
	ExpiresAt time.Time
	Principal Principal
}

// newSecret returns 256 random bits from random in lowercase hexadecimal:
// a session's or a password link's secret.
func newSecret(random io.Reader) (string, error) {
	buf := make([]byte, secretBytes)
	if _, err := io.ReadFull(random, buf); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// isSecret reports whether s has the form newSecret returns, so a malformed
// secret never reaches the database.
func isSecret(s string) bool {
	return len(s) == secretLen && isLowerHex(s)
}

// SignIn starts a session for the active user whose username and password
// these are. Every refusal wraps [ErrSignInFailed]; the wrapped text names a
// username only when it is a real one, since a person may have typed their
// password in its place. Checking a password takes the same time whether or
// not the username exists, and waits while two others are in progress; a
// ctx that ends first returns its error. A failed query is a different
// error, so an outage is never reported as a wrong password.
func (s *Service) SignIn(ctx context.Context, username, password string) (Started, error) {
	done, err := s.hashSlot(ctx)
	if err != nil {
		return Started{}, err
	}
	defer done()
	var (
		p          Principal
		hash       *string
		disabledAt *time.Time
	)
	err = pgx.ErrNoRows
	if usernamePattern.MatchString(username) {
		err = s.db.QueryRow(ctx, `SELECT id, username, display_name, is_admin, password_hash, disabled_at
			FROM users WHERE username = $1`, username).Scan(&p.UserID, &p.Username, &p.DisplayName, &p.Admin,
			&hash, &disabledAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		passwordMatches(password, dummyHash)
		return Started{}, fmt.Errorf("%w: unknown user", ErrSignInFailed)
	}
	if err != nil {
		return Started{}, fmt.Errorf("look up user for sign-in: %w", database.Redact(err))
	}
	stored := dummyHash
	if hash != nil {
		stored = *hash
	}
	matches := passwordMatches(password, stored)
	switch {
	case hash == nil:
		return Started{}, fmt.Errorf("%w: user %s has no password", ErrSignInFailed, quoteUsername(p.Username))
	case !matches:
		return Started{}, fmt.Errorf("%w: wrong password for user %s", ErrSignInFailed, quoteUsername(p.Username))
	case disabledAt != nil:
		return Started{}, fmt.Errorf("%w: user %s is disabled", ErrSignInFailed, quoteUsername(p.Username))
	}
	secret, err := newSecret(s.random)
	if err != nil {
		return Started{}, err
	}
	now := s.now()
	started := Started{Secret: secret, ExpiresAt: now.Add(SessionLifetime), Principal: p}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		// A password change or a disable that committed while the password
		// was checked would leave this session open, since it ended only
		// the sessions that existed then. So the user is checked again
		// under a lock that both must wait for.
		var current *string
		var disabled *time.Time
		if err := tx.QueryRow(ctx, `SELECT password_hash, disabled_at FROM users WHERE id = $1 FOR SHARE`,
			p.UserID).Scan(&current, &disabled); err != nil {
			return fmt.Errorf("lock user %s for sign-in: %w", quoteUsername(p.Username), database.Redact(err))
		}
		if current == nil || *current != *hash || disabled != nil {
			return fmt.Errorf("%w: user %s changed during sign-in", ErrSignInFailed, quoteUsername(p.Username))
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sessions (user_id, secret_hash, expires_at, last_seen_at, created_at)
			VALUES ($1, $2, $3, $4, $4)`, p.UserID, hashSecret(secret), started.ExpiresAt, now); err != nil {
			return fmt.Errorf("start session for user %s: %w", quoteUsername(p.Username), database.Redact(err))
		}
		return nil
	})
	if err != nil {
		return Started{}, err
	}
	return started, nil
}

// Session returns who a session's secret authenticates and when the
// session now ends. A use more than an hour after the last one that moved
// it moves the session's end to [SessionLifetime] from now, and records the
// use. Every refusal wraps [ErrInvalidSession]; a failed query is a
// different error.
func (s *Service) Session(ctx context.Context, secret string) (Principal, time.Time, error) {
	if !isSecret(secret) {
		return Principal{}, time.Time{}, fmt.Errorf("%w: malformed", ErrInvalidSession)
	}
	var (
		p                   Principal
		id                  int64
		expiresAt           time.Time
		endedAt, disabledAt *time.Time
	)
	err := s.db.QueryRow(ctx, `SELECT s.id, s.expires_at, s.ended_at, u.id, u.username, u.display_name, u.is_admin,
			u.disabled_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.secret_hash = $1`, hashSecret(secret)).Scan(&id, &expiresAt, &endedAt, &p.UserID, &p.Username,
		&p.DisplayName, &p.Admin, &disabledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, time.Time{}, fmt.Errorf("%w: unknown session", ErrInvalidSession)
	}
	if err != nil {
		return Principal{}, time.Time{}, fmt.Errorf("look up session: %w", database.Redact(err))
	}
	now := s.now()
	switch {
	case endedAt != nil:
		return Principal{}, time.Time{}, fmt.Errorf("%w: session %d ended", ErrInvalidSession, id)
	case !now.Before(expiresAt):
		return Principal{}, time.Time{}, fmt.Errorf("%w: session %d expired", ErrInvalidSession, id)
	case disabledAt != nil:
		return Principal{}, time.Time{}, fmt.Errorf("%w: user %s is disabled", ErrInvalidSession,
			quoteUsername(p.Username))
	}
	if next := now.Add(SessionLifetime); next.Sub(expiresAt) >= sessionSlide {
		// The renewal checks again that the session is open, so one that a
		// password change or a revoke ended since the check above stays
		// ended rather than gaining another month.
		tag, err := s.db.Exec(ctx, `UPDATE sessions SET expires_at = $2, last_seen_at = $3
			WHERE id = $1 AND ended_at IS NULL AND expires_at > $3`, id, next, now)
		if err != nil {
			return Principal{}, time.Time{}, fmt.Errorf("record use of session %d: %w", id, database.Redact(err))
		}
		if tag.RowsAffected() == 0 {
			return Principal{}, time.Time{}, fmt.Errorf("%w: session %d ended during use", ErrInvalidSession, id)
		}
		expiresAt = next
	}
	return p, expiresAt, nil
}

// EndSession ends the session whose secret this is, as signing out does.
// A secret that is malformed, unknown, or already ended changes nothing
// and is not an error, so signing out twice is harmless.
func (s *Service) EndSession(ctx context.Context, secret string) error {
	if !isSecret(secret) {
		return nil
	}
	if _, err := s.db.Exec(ctx, `UPDATE sessions SET ended_at = now() WHERE secret_hash = $1 AND ended_at IS NULL`,
		hashSecret(secret)); err != nil {
		return fmt.Errorf("end session: %w", database.Redact(err))
	}
	return nil
}

// endUserAccess ends every session and unused password link of the user
// with id, or of every user when id is 0, as of now, and returns how many
// of the sessions were still live. Disabling a user, setting a password,
// and revoking everything all end sessions this way. Expired sessions are
// ended too, since one whose renewal is already under way could otherwise
// come back.
func endUserAccess(ctx context.Context, tx pgx.Tx, id int64, now time.Time) (int64, error) {
	if _, err := tx.Exec(ctx, `UPDATE password_links SET ended_at = $2
		WHERE ended_at IS NULL AND ($1 = 0 OR user_id = $1)`, id, now); err != nil {
		return 0, fmt.Errorf("end password links: %w", database.Redact(err))
	}
	rows, err := tx.Query(ctx, `UPDATE sessions SET ended_at = $2
		WHERE ended_at IS NULL AND ($1 = 0 OR user_id = $1) RETURNING expires_at > $2`, id, now)
	if err != nil {
		return 0, fmt.Errorf("end sessions: %w", database.Redact(err))
	}
	live, err := pgx.CollectRows(rows, pgx.RowTo[bool])
	if err != nil {
		return 0, fmt.Errorf("end sessions: %w", database.Redact(err))
	}
	var n int64
	for _, ok := range live {
		if ok {
			n++
		}
	}
	return n, nil
}
