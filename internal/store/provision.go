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
// account under CLI owner authority. Reissuing cancels the previous link.
// Recovery replaces credentials only when enrollment succeeds. Return the
// secret once, privately. Never log it or put it in an HTTP request URL.
func Provision(ctx context.Context, db *pgxpool.Pool, site *passkey.Site, username string, recovery bool) (ProvisionedLink, error) {
	if site == nil {
		return ProvisionedLink{}, errors.New("enrollment requires a configured web origin")
	}
	var link ProvisionedLink
	var user pgtype.UUID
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
		var err error
		link, err = issueLink(ctx, tx, site, user, pgtype.UUID{}, recovery)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ProvisionedLink{}, errors.New("invite requires an enabled account without passkeys, recover requires one with passkeys")
	}
	if err != nil {
		return ProvisionedLink{}, &accountError{"issue enrollment link", err}
	}
	return link, nil
}

// Callers hold the target account lock and have checked enrollment state.
func issueLink(ctx context.Context, tx pgx.Tx, site *passkey.Site, user, issuer pgtype.UUID, recovery bool) (ProvisionedLink, error) {
	if err := cancelLinks(ctx, tx, user); err != nil {
		return ProvisionedLink{}, err
	}
	secret := rand.Text()
	digest := sha256.Sum256([]byte(secret))
	var id pgtype.UUID
	var expires time.Time
	err := tx.QueryRow(ctx, `INSERT INTO public.provisioning_tokens(user_id,token_hash,origin,recovery,issued_by)
        VALUES ($1,$2,$3,$4,$5) RETURNING id,expires`, user, digest[:], site.Origin(), recovery, issuer).Scan(&id, &expires)
	if err != nil {
		return ProvisionedLink{}, &accountError{"issue enrollment link", err}
	}
	// Only the fragment carries the secret. It stays out of HTTP request targets.
	return ProvisionedLink{id, site.Origin() + "/api/v1/auth/#" + secret, expires.UTC()}, nil
}

func cancelLinks(ctx context.Context, tx pgx.Tx, user pgtype.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE public.provisioning_tokens SET revoked=statement_timestamp()
        WHERE user_id=$1 AND consumed_at IS NULL AND revoked IS NULL`, user)
	if err != nil {
		return &accountError{"cancel enrollment links", err}
	}
	return nil
}

// ProvisionedLink contains a one-time enrollment secret. Deliver it
// privately and never log or cache it.
type ProvisionedLink struct {
	ID      pgtype.UUID `json:"id"`
	URL     string      `json:"url"`
	Expires time.Time   `json:"expires"`
}

// RevokeLink cancels an outstanding invitation or recovery by public ID
// under owner authority. This also invalidates registrations in progress.
func RevokeLink(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) error {
	err := administer(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT id FROM public.users WHERE id=(
            SELECT user_id FROM public.provisioning_tokens WHERE id=$1) FOR NO KEY UPDATE`, id); err != nil {
			return err
		}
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
// or a session with recent passkey verification. Keep the entire value server-side.
type Enrollment struct {
	Handle              []byte
	Name                string
	Exclude             [][]byte
	user, link, session pgtype.UUID
	recovery            bool
}

const liveLink = ` revoked IS NULL AND consumed_at IS NULL AND expires > statement_timestamp()`

// LinkEnrollment validates a secret for the configured HTTPS origin without
// consuming it. A link grants permission to enroll only, with no archive access.
func LinkEnrollment(ctx context.Context, db *pgxpool.Pool, origin, secret string) (Enrollment, error) {
	if origin == "" || secret == "" {
		return Enrollment{}, ErrUnauthorized
	}
	var e Enrollment
	digest := sha256.Sum256([]byte(secret))
	err := db.QueryRow(ctx, `SELECT u.id,u.passkey_handle,t.name,p.id,p.recovery
        FROM (SELECT * FROM public.provisioning_tokens WHERE token_hash=$1 AND origin=$2 AND `+liveLink+`) p
        JOIN public.users u ON u.id=p.user_id JOIN public.technicians t ON t.id=u.id
        WHERE u.disabled IS NULL`, digest[:], origin).Scan(&e.user, &e.Handle, &e.Name, &e.link, &e.recovery)
	return e, webError("validate enrollment link", err)
}

// AdditionalEnrollment requires passkey verification on this session within
// five minutes. Supply only the identity returned by [AuthenticateSession].
func AdditionalEnrollment(ctx context.Context, db *pgxpool.Pool, login Login) (Enrollment, error) {
	e := Enrollment{user: login.Actor.ID, session: login.ID}
	err := db.QueryRow(ctx, `SELECT u.passkey_handle,t.name,
        ARRAY(SELECT credential_key FROM public.passkeys WHERE user_id=u.id AND revoked IS NULL)
        FROM public.users u JOIN public.technicians t USING (id)
        WHERE u.id=$1 AND u.disabled IS NULL AND EXISTS (`+recentPasskeySession+`)`, e.user, e.session).Scan(&e.Handle, &e.Name, &e.Exclude)
	return e, webError("authorize passkey enrollment", err)
}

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
		return checkSession(ctx, tx, e.user, current, true)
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
