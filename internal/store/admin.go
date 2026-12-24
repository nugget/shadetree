package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/passkey"
)

// ErrAccountConflict reports a duplicate username, an unsafe self-edit
// or an operation incompatible with the current account state.
var ErrAccountConflict = errors.New("account operation conflicts with current state")

// Never project preferences, handles, credential material or link secrets.
const userQuery = `SELECT u.id, ` + userProfileColumns + `, u.disabled,
    EXISTS (SELECT FROM public.passkeys WHERE user_id=u.id AND revoked IS NULL),
    p.id,p.recovery,p.expires,p.issued_by,u.profile_picture IS NOT NULL
    FROM public.users u LEFT JOIN (
        SELECT user_id,id,recovery,expires,issued_by FROM public.provisioning_tokens WHERE ` + liveLink + `
    ) p ON p.user_id=u.id`

func scanUser(row pgx.Row) (account.User, error) {
	var v account.User
	var link account.PendingLink
	var hasPicture bool
	var recovery *bool
	var expires *time.Time
	dest := append([]any{&v.ID}, userProfileDest(&v.Profile)...)
	err := row.Scan(append(dest, &v.Disabled, &v.HasPasskey, &link.ID, &recovery, &expires, &link.IssuedBy, &hasPicture)...)
	if err != nil {
		return account.User{}, err
	}
	v.PictureURL = pictureURL(v.ID, hasPicture && v.Disabled == nil)
	if v.Disabled != nil {
		v.Disabled = new(v.Disabled.UTC())
	}
	if link.ID.Valid {
		link.Recovery = *recovery
		link.Expires = expires.UTC()
		v.PendingLink = &link
	}
	return v, nil
}

// Users lists all accounts for an administrator, including disabled users,
// ordered by username in C collation. The result never contains credentials.
func Users(ctx context.Context, db *pgxpool.Pool) ([]account.User, error) {
	rows, err := db.Query(ctx, userQuery+` ORDER BY u.username COLLATE "C",u.id`)
	if err != nil {
		return nil, database.Redact(err)
	}
	users, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (account.User, error) { return scanUser(row) })
	if err != nil {
		return nil, database.Redact(err)
	}
	return users, nil
}

// User returns a single administrator-facing account and the unquoted
// version of its profile, picture path, access state and pending link.
// The picture bytes have a separate version. Missing IDs return [ErrRecordNotFound].
func User(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (account.User, string, error) {
	return readUser(ctx, db, id)
}

func readUser(ctx context.Context, db rowReader, id pgtype.UUID) (account.User, string, error) {
	user, err := scanUser(db.QueryRow(ctx, userQuery+" WHERE u.id=$1", id))
	if err != nil {
		return account.User{}, "", recordError(err)
	}
	version, err := recordVersion(id, user)
	return user, version, err
}

// Two administrators may edit one another. Lock both rows in UUID order
// and check the actor again after waiting. No administrator can remove
// their own access or race a peer into removing the last administrator.
func lockAdmin(ctx context.Context, tx pgx.Tx, actor, target pgtype.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT id FROM public.users WHERE id IN ($1,$2) ORDER BY id FOR NO KEY UPDATE`, actor, target); err != nil {
		return database.Redact(err)
	}
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM public.users WHERE id=$1 AND disabled IS NULL AND role='admin')`, actor).Scan(&ok)
	if err != nil {
		return database.Redact(err)
	}
	if !ok {
		return ErrUnauthorized
	}
	return nil
}

func editUser(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, change func(pgx.Tx, account.User) error) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		if err := lockAdmin(ctx, tx, actor, id); err != nil {
			return err
		}
		user, current, err := readUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if version != current {
			return ErrStaleRecord
		}
		return change(tx, user)
	})
}

func saveUserProfile(ctx context.Context, tx pgx.Tx, query string, id pgtype.UUID, p account.Profile) error {
	_, err := tx.Exec(ctx, query, userProfileArgs(id, p)...)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "users_username_key" {
		return ErrAccountConflict
	}
	return database.Redact(err)
}

// CreateUser creates an enabled account without credentials for an
// authenticated administrator. Reusing a request key with the same profile
// returns the original ID. A disabled account still owns its username.
func CreateUser(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, p account.Profile) (pgtype.UUID, error) {
	if err := p.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	// A concurrent rename needs to update the unique username. Taking
	// the receipt's key-share lock first could block that rename while
	// we wait for its account lock.
	lock := func(tx pgx.Tx) error { return lockAdmin(ctx, tx, actor, pgtype.UUID{}) }
	return database.CreateRecordWithLock(ctx, db, actor, key, "user.v1", p, lock, func(tx pgx.Tx, id pgtype.UUID) error {
		return saveUserProfile(ctx, tx, userProfileInsert, id, p)
	})
}

// ReplaceUser replaces an enabled profile under the version from [User]. A new
// username or role cancels links issued for the previous identity. Changes
// preserve the account ID, picture, disabled state, preferences and credentials.
func ReplaceUser(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, p account.Profile) error {
	if err := p.Validate(); err != nil {
		return err
	}
	return editUser(ctx, db, actor, id, version, func(tx pgx.Tx, user account.User) error {
		if user.Disabled != nil || (id == actor && Role(p.Role) != Admin) {
			return ErrAccountConflict
		}
		if p.Username != user.Username || p.Role != user.Role {
			if err := cancelLinks(ctx, tx, id); err != nil {
				return err
			}
		}
		return saveUserProfile(ctx, tx, userProfileUpdate, id, p)
	})
}

// DisableUser withdraws another user's access while preserving attribution,
// passkeys and username. Sessions, bearer tokens and pending enrollment links
// are revoked permanently. Pass the version returned by [User].
func DisableUser(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return editUser(ctx, db, actor, id, version, func(tx pgx.Tx, user account.User) error {
		if actor == id || user.Disabled != nil {
			return ErrAccountConflict
		}
		if err := cancelLinks(ctx, tx, id); err != nil {
			return err
		}
		for _, query := range []string{
			"UPDATE public.sessions SET revoked=statement_timestamp() WHERE user_id=$1 AND revoked IS NULL",
			"UPDATE public.api_tokens SET revoked=statement_timestamp() WHERE user_id=$1 AND revoked IS NULL",
			"UPDATE public.users SET disabled=statement_timestamp() WHERE id=$1",
		} {
			if _, err := tx.Exec(ctx, query, id); err != nil {
				return database.Redact(err)
			}
		}
		return nil
	})
}

// EnableUser restores the account under its existing role and registered
// passkeys. A current version from [User] is required. Previously revoked
// sessions, links and tokens stay revoked.
func EnableUser(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return editUser(ctx, db, actor, id, version, func(tx pgx.Tx, user account.User) error {
		if user.Disabled == nil {
			return ErrAccountConflict
		}
		_, err := tx.Exec(ctx, "UPDATE public.users SET disabled=NULL WHERE id=$1", id)
		return database.Redact(err)
	})
}

// IssueUserLink replaces any pending link for an enabled account under
// the version from [User]. Use the authenticated administrator's [Login].
// Invitations require no active keys. Recovery requires an enrolled peer
// and a passkey verified on this administrator's session within five minutes.
// Deliver the result once. A lost response requires a fresh read and reissue.
func IssueUserLink(ctx context.Context, db *pgxpool.Pool, site *passkey.Site, login Login, id pgtype.UUID, version string, recovery bool) (ProvisionedLink, error) {
	if site == nil {
		return ProvisionedLink{}, ErrRecordNotFound
	}
	var result ProvisionedLink
	err := editUser(ctx, db, login.Actor.ID, id, version, func(tx pgx.Tx, user account.User) error {
		if recovery {
			if err := checkSession(ctx, tx, login.Actor.ID, login.ID, true); err != nil {
				return err
			}
			if id == login.Actor.ID {
				return ErrAccountConflict
			}
		}
		if user.Disabled != nil || user.HasPasskey != recovery {
			return ErrAccountConflict
		}
		var err error
		result, err = issueLink(ctx, tx, site, id, login.Actor.ID, recovery)
		return err
	})
	if err != nil {
		return ProvisionedLink{}, err
	}
	return result, nil
}

// CancelUserLink cancels only the named pending link for this account,
// including any enrollment in progress. Use the version from [User].
func CancelUserLink(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, link pgtype.UUID) error {
	return editUser(ctx, db, actor, id, version, func(tx pgx.Tx, user account.User) error {
		if user.PendingLink == nil || user.PendingLink.ID != link {
			return ErrRecordNotFound
		}
		return cancelLinks(ctx, tx, id)
	})
}
