package store

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
)

// Actor is the local account behind a request. Permissions belong to the
// account and must be resolved again on each request.
type Actor struct {
	ID      pgtype.UUID
	IsAdmin bool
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

// AddUser creates an enabled account without credentials using the database
// owner's authority. The username must be nonempty UTF-8 without control
// characters or surrounding whitespace. Existing names, including disabled
// accounts, return an error and leave the account unchanged. Use [IssueToken]
// separately to grant a client access.
func AddUser(ctx context.Context, db *pgxpool.Pool, username string, isAdmin bool) (Actor, error) {
	if username == "" || !utf8.ValidString(username) || strings.TrimSpace(username) != username ||
		strings.IndexFunc(username, unicode.IsControl) >= 0 {
		return Actor{}, errors.New("expected a nonempty UTF-8 username without control characters or surrounding whitespace")
	}
	var user Actor
	err := administer(ctx, db, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO public.users(username,is_admin) VALUES ($1,$2)
			ON CONFLICT (username) DO NOTHING RETURNING id,is_admin`, username, isAdmin).Scan(&user.ID, &user.IsAdmin)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, errors.New("username already exists")
	}
	if err != nil {
		return Actor{}, &accountError{"add user", err}
	}
	return user, nil
}
