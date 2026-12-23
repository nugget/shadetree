package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
)

// Passkey describes an active credential without exposing verification material.
// LastUsed is absent until the first login after registration.
type Passkey struct {
	ID       pgtype.UUID `json:"id"`
	Name     string      `json:"name"`
	Added    time.Time   `json:"added"`
	LastUsed *time.Time  `json:"last_used_at,omitempty"`
	Current  bool        `json:"current"`
}

// Session describes a signed-in browser, including its absolute expiry.
// The idle timeout or a revocation can end access earlier.
type Session struct {
	ID         pgtype.UUID `json:"id"`
	PasskeyID  pgtype.UUID `json:"passkey_id"`
	Name       string      `json:"name"`
	Personal   bool        `json:"personal"`
	Added      time.Time   `json:"added"`
	LastActive time.Time   `json:"last_active_at"`
	Expires    time.Time   `json:"expires"`
	Current    bool        `json:"current"`
}

// Passkeys lists the authenticated account's active keys, newest first.
func Passkeys(ctx context.Context, db *pgxpool.Pool, l Login) ([]Passkey, error) {
	rows, err := db.Query(ctx, `SELECT id,name,added,last_used_at,id=$2 FROM public.passkeys
        WHERE user_id=$1 AND revoked IS NULL ORDER BY added DESC,id`, l.Actor.ID, l.Key)
	if err != nil {
		return nil, webError("query passkeys", err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Passkey])
	return keys, webError("read passkeys", err)
}

// Sessions lists the authenticated account's active sessions by most recent use.
func Sessions(ctx context.Context, db *pgxpool.Pool, l Login) ([]Session, error) {
	rows, err := db.Query(ctx, `SELECT s.id,k.id,s.name,s.personal,s.added,s.last_active_at,s.expires,s.id=$2
        FROM public.sessions s JOIN public.passkeys k ON k.id=s.passkey_id
        WHERE k.user_id=$1 AND `+activeSession+` ORDER BY s.last_active_at DESC,s.id`, l.Actor.ID, l.ID)
	if err != nil {
		return nil, webError("query sessions", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Session])
	return list, webError("read sessions", err)
}

func changeAccess(ctx context.Context, db *pgxpool.Pool, l Login, fresh bool, change func(pgx.Tx) error) error {
	err := database.Write(ctx, db, l.Actor.ID, func(tx pgx.Tx) error {
		if err := lockAccount(ctx, tx, l.Actor.ID); err != nil {
			return err
		}
		query := `SELECT FROM public.sessions s JOIN public.passkeys k ON k.id=s.passkey_id
            WHERE k.user_id=$1 AND s.id=$2 AND ` + activeSession
		if fresh {
			query = recentSession
		}
		var ok bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS ("+query+")", l.Actor.ID, l.ID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrUnauthorized
		}
		return change(tx)
	})
	return webError("change account access", err)
}

// SignOut revokes one session of the authenticated account. With a zero
// target it ends all other sessions and leaves the caller signed in.
func SignOut(ctx context.Context, db *pgxpool.Pool, l Login, target pgtype.UUID) error {
	return changeAccess(ctx, db, l, false, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE public.sessions s SET revoked=statement_timestamp()
            FROM public.passkeys k WHERE s.passkey_id=k.id AND k.user_id=$1 AND s.revoked IS NULL
            AND (s.id=$2 OR ($2::uuid IS NULL AND s.id<>$3))`, l.Actor.ID, target, l.ID)
		if err == nil && target.Valid && tag.RowsAffected() == 0 {
			return ErrRecordNotFound
		}
		return err
	})
}

// RenamePasskey changes only the authenticated user's display label.
func RenamePasskey(ctx context.Context, db *pgxpool.Pool, l Login, key pgtype.UUID, name string) error {
	return changeAccess(ctx, db, l, false, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE public.passkeys SET name=$3 WHERE user_id=$1 AND id=$2 AND revoked IS NULL`, l.Actor.ID, key, name)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrRecordNotFound
		}
		return err
	})
}

// ErrLastPasskey prevents removing the final sign-in method outside recovery.
var ErrLastPasskey = errors.New("cannot revoke the last passkey")

// RevokePasskey disables a credential and all its sessions atomically.
// Require a recent sign-in. Return [ErrLastPasskey] if it is the only key.
func RevokePasskey(ctx context.Context, db *pgxpool.Pool, l Login, key pgtype.UUID) error {
	if !key.Valid {
		return ErrRecordNotFound
	}
	return changeAccess(ctx, db, l, true, func(tx pgx.Tx) error {
		if err := revokeKeys(ctx, tx, l.Actor.ID, key); err != nil {
			return err
		}
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM public.passkeys WHERE user_id=$1 AND revoked IS NULL)`, l.Actor.ID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrLastPasskey
		}
		return nil
	})
}

// Recovery deliberately passes a null key to revoke every credential.
func revokeKeys(ctx context.Context, tx pgx.Tx, user, key pgtype.UUID) error {
	tag, err := tx.Exec(ctx, `UPDATE public.passkeys SET revoked=statement_timestamp()
        WHERE user_id=$1 AND ($2::uuid IS NULL OR id=$2) AND revoked IS NULL`, user, key)
	if err != nil {
		return err
	}
	if key.Valid && tag.RowsAffected() == 0 {
		return ErrRecordNotFound
	}
	_, err = tx.Exec(ctx, `UPDATE public.sessions s SET revoked=statement_timestamp()
        FROM public.passkeys k WHERE s.passkey_id=k.id AND k.user_id=$1
        AND ($2::uuid IS NULL OR k.id=$2) AND s.revoked IS NULL`, user, key)
	return err
}
