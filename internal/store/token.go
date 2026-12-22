package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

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

// ErrUnauthorized covers unknown, expired and revoked tokens and disabled
// accounts. Callers must not disclose which condition failed.
var ErrUnauthorized = errors.New("invalid credential")

const actorQuery = `SELECT u.id,u.is_admin FROM public.api_tokens t
	JOIN public.users u ON u.id=t.user_id
	WHERE t.token_hash=$1 AND u.disabled IS NULL AND t.revoked IS NULL
	AND (t.expires IS NULL OR t.expires > statement_timestamp())`

// A pgx error can include the bound digest. Preserve the cause for timeout
// and cancellation checks without interpolating it into diagnostics.
type credentialError struct {
	action string
	cause  error
}

func (e *credentialError) Error() string { return "could not " + e.action }
func (e *credentialError) Unwrap() error { return e.cause }

// Authenticate resolves a bearer secret to an active [Actor]. Expiration
// is exclusive, measured at the start of the PostgreSQL statement. It
// returns [ErrUnauthorized] for rejected credentials. Never log the secret,
// the digest or a driver error that could include the bound parameters.
func Authenticate(ctx context.Context, db *pgxpool.Pool, secret string) (Actor, error) {
	if secret == "" {
		return Actor{}, ErrUnauthorized
	}
	digest := sha256.Sum256([]byte(secret))
	var actor Actor
	err := db.QueryRow(ctx, actorQuery, digest[:]).Scan(&actor.ID, &actor.IsAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, ErrUnauthorized
	}
	if err != nil {
		return Actor{}, &credentialError{"authenticate account", err}
	}
	return actor, nil
}

// IssueToken creates a named credential for an existing enabled user using
// the database owner's authority. A nil expiry leaves it valid until revoked
// or the account is disabled. Only the caller receives the secret, once the
// transaction commits. Treat it as sensitive even if delivery fails.
func IssueToken(ctx context.Context, db *pgxpool.Pool, username, name string, expires *time.Time) (pgtype.UUID, string, error) {
	if strings.TrimSpace(username) == "" || strings.TrimSpace(name) == "" {
		return pgtype.UUID{}, "", errors.New("token requires a username and a name")
	}
	secret := rand.Text()
	digest := sha256.Sum256([]byte(secret))
	var id pgtype.UUID
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := database.SetLocalOwner(ctx, tx); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO public.api_tokens(user_id,name,token_hash,expires)
			SELECT id,$2,$3,$4::timestamptz FROM public.users
			WHERE username=$1 AND disabled IS NULL AND ($4 IS NULL OR $4 > statement_timestamp())
			RETURNING id`, username, name, digest[:], expires).Scan(&id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, "", errors.New("token requires an enabled account and a future expiry if supplied")
	}
	if err != nil {
		return pgtype.UUID{}, "", &credentialError{"issue token", err}
	}
	return id, secret, nil
}

// RevokeToken withdraws a credential by ID using the database owner's
// authority. It returns an error for unknown or already revoked IDs and
// preserves the first revocation timestamp.
func RevokeToken(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) error {
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := database.SetLocalOwner(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE public.api_tokens SET revoked=statement_timestamp()
			WHERE id=$1 AND revoked IS NULL`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("unknown or already revoked token")
	}
	if err != nil {
		return &credentialError{"revoke token", err}
	}
	return nil
}
