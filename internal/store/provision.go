package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/passkey"
)

// Provision issues a 24-hour, single-use enrollment secret for an enabled
// account. Only the owner can issue it. Reissuing cancels the previous link.
// Recovery replaces credentials only when enrollment succeeds. Return the
// secret once, privately. Never log it or put it in an HTTP request URL.
func Provision(ctx context.Context, db *pgxpool.Pool, site *passkey.Site, username string, recovery bool) (pgtype.UUID, string, time.Time, error) {
	secret := rand.Text()
	digest := sha256.Sum256([]byte(secret))
	var id, user pgtype.UUID
	var expires time.Time
	err := administer(ctx, db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT id FROM public.users WHERE username=$1 AND disabled IS NULL FOR NO KEY UPDATE`, username).Scan(&user); err != nil {
			return err
		}
		var enrolled bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM public.passkeys WHERE user_id=$1 AND revoked IS NULL)`, user).Scan(&enrolled); err != nil {
			return err
		}
		if enrolled != recovery {
			return pgx.ErrNoRows
		}
		if _, err := tx.Exec(ctx, `UPDATE public.provisioning_tokens SET revoked=statement_timestamp()
            WHERE user_id=$1 AND consumed_at IS NULL AND revoked IS NULL`, user); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO public.provisioning_tokens(user_id,token_hash,origin,recovery)
            VALUES ($1,$2,$3,$4) RETURNING id,expires`, user, digest[:], site.Origin(), recovery).Scan(&id, &expires)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, "", time.Time{}, errors.New("invite requires an enabled account without passkeys, recover requires one with passkeys")
	}
	if err != nil {
		return pgtype.UUID{}, "", time.Time{}, &accountError{"issue enrollment link", err}
	}
	return id, secret, expires.UTC(), nil
}

// RevokeLink cancels an outstanding invitation or recovery by public ID
// under owner authority. This also invalidates registrations in progress.
func RevokeLink(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) error {
	err := administer(ctx, db, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `UPDATE public.provisioning_tokens SET revoked=statement_timestamp()
            WHERE id=$1 AND revoked IS NULL AND consumed_at IS NULL RETURNING id`, id).Scan(&id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("unknown or inactive enrollment link")
	}
	if err != nil {
		return &accountError{"revoke enrollment link", err}
	}
	return nil
}

// Enrollment binds one challenge to an enabled account and either a link
// or a recently authenticated session. Keep the entire value server-side.
type Enrollment struct {
	Handle              []byte
	Name                string
	Exclude             [][]byte
	user, link, session pgtype.UUID
	recovery            bool
}

const liveLink = ` revoked IS NULL AND consumed_at IS NULL AND expires > statement_timestamp()`

// LinkEnrollment validates a secret without consuming it. A link grants
// permission to enroll only, with no archive access.
func LinkEnrollment(ctx context.Context, db *pgxpool.Pool, site *passkey.Site, secret string) (Enrollment, error) {
	var e Enrollment
	digest := sha256.Sum256([]byte(secret))
	err := db.QueryRow(ctx, `SELECT u.id,u.passkey_handle,t.name,p.id,p.recovery
        FROM (SELECT * FROM public.provisioning_tokens WHERE token_hash=$1 AND origin=$2 AND `+liveLink+`) p
        JOIN public.users u ON u.id=p.user_id JOIN public.technicians t ON t.id=u.id
        WHERE u.disabled IS NULL`, digest[:], site.Origin()).Scan(&e.user, &e.Handle, &e.Name, &e.link, &e.recovery)
	return e, webError("validate enrollment link", err)
}

// AdditionalEnrollment authorizes another passkey for a recently verified
// session. Supply only the identity returned by [AuthenticateSession].
func AdditionalEnrollment(ctx context.Context, db *pgxpool.Pool, login Login) (Enrollment, error) {
	e := Enrollment{user: login.Actor.ID, session: login.ID}
	err := db.QueryRow(ctx, `SELECT u.passkey_handle,t.name,
        ARRAY(SELECT credential_key FROM public.passkeys WHERE user_id=u.id AND revoked IS NULL)
        FROM public.users u JOIN public.technicians t USING (id)
        WHERE u.id=$1 AND u.disabled IS NULL AND EXISTS (`+recentSession+`)`, e.user, e.session).Scan(&e.Handle, &e.Name, &e.Exclude)
	return e, webError("authorize passkey enrollment", err)
}

// A recently verified session is required for changes that could give
// permanent access or lock out another authenticator.
const recentSession = `SELECT FROM public.sessions s JOIN public.passkeys k ON k.id=s.passkey_id
    WHERE k.user_id=$1 AND s.id=$2 AND s.added>statement_timestamp()-interval '5 minutes' AND ` + activeSession

// Serialize changes for one account while allowing foreign key references
// from unrelated archive writes. Recheck all grants after acquiring this lock.
func lockAccount(ctx context.Context, tx pgx.Tx, user pgtype.UUID) error {
	var id pgtype.UUID
	return tx.QueryRow(ctx, `SELECT id FROM public.users WHERE id=$1 AND disabled IS NULL FOR NO KEY UPDATE`, user).Scan(&id)
}

func (e Enrollment) consume(ctx context.Context, tx pgx.Tx, origin string, current pgtype.UUID) error {
	if e.session.Valid {
		if current != e.session {
			return ErrUnauthorized
		}
		return tx.QueryRow(ctx, `SELECT 1 WHERE EXISTS (`+recentSession+`)`, e.user, current).Scan(new(int))
	}
	if !e.link.Valid {
		return ErrUnauthorized
	}
	err := tx.QueryRow(ctx, `UPDATE public.provisioning_tokens SET consumed_at=statement_timestamp()
        WHERE id=$1 AND user_id=$2 AND origin=$3 AND recovery=$4 AND `+liveLink+` RETURNING id`,
		e.link, e.user, origin, e.recovery).Scan(&e.link)
	if err != nil {
		return err
	}
	if e.recovery {
		return revokeKeys(ctx, tx, e.user, pgtype.UUID{})
	}
	return tx.QueryRow(ctx, `SELECT 1 WHERE NOT EXISTS (
        SELECT FROM public.passkeys WHERE user_id=$1 AND revoked IS NULL)`, e.user).Scan(new(int))
}
