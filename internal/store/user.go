package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/database"
)

// Role is an account's site-wide archive permission. The zero value grants no access.
type Role string

const (
	// Guest permits only designated fleet reads. It cannot be assigned to an account.
	Guest Role = "guest"
	// Viewer can read the entire fleet, including original files, and
	// change the account's own preferences and profile picture.
	Viewer Role = "viewer"
	// Member can also create and correct records throughout the fleet.
	Member Role = "member"
	// Admin includes Member access and is required for destructive operations.
	Admin Role = "admin"
)

// Allows reports whether r satisfies the operation's minimum role.
// Unknown roles on either side always deny access.
func (r Role) Allows(minimum Role) bool {
	switch minimum {
	case Guest:
		return r == Guest || r.Allows(Viewer)
	case Viewer:
		return r == Viewer || r == Member || r == Admin
	case Member:
		return r == Member || r == Admin
	case Admin:
		return r == Admin
	default:
		return false
	}
}

// Actor identifies a local account or a virtual [Guest] with an invalid ID. Permissions belong to the
// account and must be resolved again on each request.
type Actor struct {
	ID   pgtype.UUID
	Role Role
}

// A pgx error can include a username or token digest. Preserve the cause
// for cancellation checks without interpolating it into diagnostics.
type accountError struct {
	action string
	cause  error
}

func (e *accountError) Error() string { return "could not " + e.action }
func (e *accountError) Unwrap() error { return e.cause }

// Administer accounts and tokens with owner privileges only inside this transaction.
func administer(ctx context.Context, db *pgxpool.Pool, action func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := database.SetLocalOwner(ctx, tx); err != nil {
			return err
		}
		return action(tx)
	})
}

// AddUser creates an enabled account without credentials. Supply a [Viewer],
// [Member] or [Admin] and a nonempty UTF-8 name without control characters
// or surrounding whitespace. Existing names, including disabled accounts,
// return an error. Use [IssueToken] separately to grant a client access.
func AddUser(ctx context.Context, db *pgxpool.Pool, username string, role Role) (Actor, error) {
	return writeUser(ctx, db, username, role, `INSERT INTO public.users(username,role) VALUES ($1,$2)
            ON CONFLICT (username) DO NOTHING RETURNING id,role,false`, "username already exists")
}

// SetRole changes an existing account's site-wide role. Its tokens inherit
// the new role on their next request. A role change cancels pending
// enrollment links. Disabled accounts remain disabled.
func SetRole(ctx context.Context, db *pgxpool.Pool, username string, role Role) (Actor, error) {
	return writeUser(ctx, db, username, role, `UPDATE public.users SET role=$2 WHERE username=$1
        RETURNING id,role,old.role <> new.role`, "unknown username")
}

func writeUser(ctx context.Context, db *pgxpool.Pool, username string, role Role, query, missing string) (Actor, error) {
	if !role.Allows(Viewer) {
		return Actor{}, errors.New("unknown account role")
	}
	if !account.ValidUsername(username) {
		return Actor{}, errors.New("expected a nonempty UTF-8 username without a leading dash, control characters or surrounding whitespace")
	}
	var user Actor
	err := administer(ctx, db, func(tx pgx.Tx) error {
		var roleChanged bool
		if err := tx.QueryRow(ctx, query, username, role).Scan(&user.ID, &user.Role, &roleChanged); err != nil {
			return err
		}
		if roleChanged {
			return cancelLinks(ctx, tx, user.ID)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, errors.New(missing)
	}
	if err != nil {
		return Actor{}, &accountError{"save user", err}
	}
	return user, nil
}
