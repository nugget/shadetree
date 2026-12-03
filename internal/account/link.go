package account

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
)

// PasswordLinkLifetime is how long a password link works once issued.
const PasswordLinkLifetime = 24 * time.Hour

// ErrInvalidLink wraps every reason a password link can't set a password:
// malformed, unknown, used, replaced by a newer link, expired, or its user
// disabled.
var ErrInvalidLink = errors.New("invalid password link")

// Link is a newly issued password link. Secret is its only copy.
type Link struct {
	Secret    string
	Username  string
	ExpiresAt time.Time
}

// CreatePasswordLink issues a link that sets an active user's password
// once, within [PasswordLinkLifetime], and ends the user's earlier links
// that are still unused, so only the newest works. Issuing one changes
// nothing else: the user's password and sessions stay as they are until
// the link is used. An unknown username is an error wrapping [ErrNotFound],
// and a disabled user one wrapping [ErrUserDisabled].
func (s *Service) CreatePasswordLink(ctx context.Context, username string) (Link, error) {
	secret, err := newSecret(s.random)
	if err != nil {
		return Link{}, err
	}
	link := Link{Secret: secret, Username: username, ExpiresAt: s.now().Add(PasswordLinkLifetime)}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		var id int64
		var disabledAt *time.Time
		err := tx.QueryRow(ctx, `SELECT id, disabled_at FROM users WHERE username = $1 FOR UPDATE`, username).
			Scan(&id, &disabledAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("user %s: %w", quoteUsername(username), ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("find user %s: %w", quoteUsername(username), database.Redact(err))
		}
		if disabledAt != nil {
			return fmt.Errorf("user %s: %w", quoteUsername(username), ErrUserDisabled)
		}
		if _, err := tx.Exec(ctx, `UPDATE password_links SET ended_at = now() WHERE user_id = $1 AND ended_at IS NULL`,
			id); err != nil {
			return fmt.Errorf("end earlier password links: %w", database.Redact(err))
		}
		if _, err := tx.Exec(ctx, `INSERT INTO password_links (user_id, secret_hash, expires_at) VALUES ($1, $2, $3)`,
			id, hashSecret(secret), link.ExpiresAt); err != nil {
			return fmt.Errorf("issue password link for user %s: %w", quoteUsername(username), database.Redact(err))
		}
		return writeEvent(ctx, tx, "users", id, "password_link_created", map[string]any{
			"username": username, "expires_at": link.ExpiresAt})
	})
	if err != nil {
		return Link{}, err
	}
	return link, nil
}

// PasswordLink returns the username whose password the link with this
// secret would set, without using it, so a page can show its form only
// for a link that works. A link that can't be used is an error wrapping
// [ErrInvalidLink]; a failed query is a different error.
func (s *Service) PasswordLink(ctx context.Context, secret string) (string, error) {
	link, err := s.checkLink(ctx, s.db, secret, "")
	return link.username, err
}

// SetPassword uses the link with this secret: it sets the user's password,
// ends the link and every session the user has, and returns the username.
// A password that breaks the rules is [ErrPasswordRules] and leaves the
// link unused, so the person can try again; a link that can't be used is
// an error wrapping [ErrInvalidLink]. Hashing waits its turn as
// [Service.SignIn] does.
func (s *Service) SetPassword(ctx context.Context, secret, password string) (string, error) {
	if err := CheckPassword(password); err != nil {
		return "", err
	}
	// A bad link costs no hashing. The hash is made outside the
	// transaction, so no connection waits on it, and the link is checked
	// again, locked, since it may have been used or ended meanwhile.
	link, err := s.checkLink(ctx, s.db, secret, "")
	if err != nil {
		return "", err
	}
	done, err := s.hashSlot(ctx)
	if err != nil {
		return "", err
	}
	hash, err := hashPassword(s.random, s.hashParams, password)
	done()
	if err != nil {
		return "", err
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		// The user is locked before the link, as CreatePasswordLink and
		// DisableUser lock them, so none of the three can deadlock another.
		if _, err := tx.Exec(ctx, `SELECT FROM users WHERE id = $1 FOR UPDATE`, link.userID); err != nil {
			return fmt.Errorf("lock user %s: %w", quoteUsername(link.username), database.Redact(err))
		}
		locked, err := s.checkLink(ctx, tx, secret, " FOR UPDATE OF l")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, locked.userID, hash); err != nil {
			return fmt.Errorf("set password of user %s: %w", quoteUsername(locked.username), database.Redact(err))
		}
		ended, err := endUserAccess(ctx, tx, locked.userID, s.now())
		if err != nil {
			return err
		}
		return writeEvent(ctx, tx, "users", locked.userID, "password_set", map[string]any{
			"username": locked.username, "sessions_ended": ended})
	})
	if err != nil {
		return "", err
	}
	return link.username, nil
}

// rowQuerier is what reads one row: a pool or a transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// usableLink is a password link that can still set its user's password.
type usableLink struct {
	userID   int64
	username string
}

// checkLink reads the link with secret through q, with suffix added to the
// query, such as a lock, and returns it if it can still set a password.
func (s *Service) checkLink(ctx context.Context, q rowQuerier, secret, suffix string) (usableLink, error) {
	if !isSecret(secret) {
		return usableLink{}, fmt.Errorf("%w: malformed", ErrInvalidLink)
	}
	var (
		id                  int64
		link                usableLink
		expiresAt           time.Time
		endedAt, disabledAt *time.Time
	)
	err := q.QueryRow(ctx, `SELECT l.id, l.expires_at, l.ended_at, u.id, u.username, u.disabled_at
		FROM password_links l JOIN users u ON u.id = l.user_id
		WHERE l.secret_hash = $1`+suffix, hashSecret(secret)).Scan(&id, &expiresAt, &endedAt, &link.userID,
		&link.username, &disabledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return usableLink{}, fmt.Errorf("%w: unknown link", ErrInvalidLink)
	}
	if err != nil {
		return usableLink{}, fmt.Errorf("look up password link: %w", database.Redact(err))
	}
	switch {
	case endedAt != nil:
		return usableLink{}, fmt.Errorf("%w: link %d was used or replaced", ErrInvalidLink, id)
	case !s.now().Before(expiresAt):
		return usableLink{}, fmt.Errorf("%w: link %d expired", ErrInvalidLink, id)
	case disabledAt != nil:
		return usableLink{}, fmt.Errorf("%w: user %s is disabled", ErrInvalidLink, quoteUsername(link.username))
	}
	return link, nil
}
