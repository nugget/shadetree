package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/passkey"
)

// Login identifies the local actor behind a request. ID distinguishes
// browser sessions and PasskeyID identifies the signing credential. Both
// are invalid for bearer requests. Neither ID grants access by itself.
type Login struct {
	Actor     Actor
	ID        pgtype.UUID
	PasskeyID pgtype.UUID
}

// Device describes one browser sign-in. Its name is only a label.
// The zero value of Personal selects a short, nonpersistent session.
type Device struct {
	Name     string `json:"name"`
	Personal bool   `json:"personal,omitempty"`
}

// ValidName reports whether a label fits the passkey and browser lists.
func ValidName(name string) bool {
	return name != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 100 &&
		strings.TrimSpace(name) == name && strings.IndexFunc(name, unicode.IsControl) < 0
}

func webError(action string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, ErrUnauthorized):
		return ErrUnauthorized
	default:
		return &accountError{action, err}
	}
}

// The composite foreign key already guarantees ownership. Check the
// credential's current status even if its session has not been revoked.
const activeSession = `s.revoked IS NULL AND s.expires>statement_timestamp()
    AND s.last_active_at>statement_timestamp()-CASE WHEN s.personal THEN interval '720 hours' ELSE interval '15 minutes' END
    AND EXISTS (SELECT FROM public.passkeys k WHERE k.id=s.passkey_id AND k.revoked IS NULL)`

const ownedSession = `SELECT FROM public.sessions s WHERE s.user_id=$1 AND s.id=$2 AND ` + activeSession

// Activity and sign-ins on other browsers never refresh this proof.
const recentPasskeySession = ownedSession + ` AND s.passkey_id IS NOT NULL
    AND s.passkey_verified_at > statement_timestamp()-interval '5 minutes'
    AND s.passkey_verified_at <= statement_timestamp()`

// Recheck the session after acquiring the user's account lock so waiting
// on another writer cannot extend a verification window or undo sign-out.
func checkSession(ctx context.Context, tx pgx.Tx, user, session pgtype.UUID, requireRecentPasskey bool) error {
	query := ownedSession
	if requireRecentPasskey {
		query = recentPasskeySession
	}
	err := tx.QueryRow(ctx, "SELECT 1 WHERE EXISTS ("+query+")", user, session).Scan(new(int))
	return webError("verify browser session", err)
}

// AuthenticateSession resolves one cookie under the configured origin.
// The zero expected ID is reserved for discovering the current session.
// Check the current role, disabled account, passkey and both expiry limits
// on every request. Never log the cookie or a raw driver error.
func AuthenticateSession(ctx context.Context, db *pgxpool.Pool, origin, secret string, expected pgtype.UUID) (Login, error) {
	if secret == "" || origin == "" {
		return Login{}, ErrUnauthorized
	}
	digest := sha256.Sum256([]byte(secret))
	var l Login
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `UPDATE public.sessions s SET last_active_at=statement_timestamp()
            FROM public.users u
            WHERE s.user_id=u.id AND s.token_hash=$1 AND s.origin=$2 AND ($3::uuid IS NULL OR s.id=$3)
              AND u.disabled IS NULL AND `+activeSession+` RETURNING s.user_id,u.role,s.id,s.passkey_id`,
			digest[:], origin, expected).Scan(&l.Actor.ID, &l.Actor.Role, &l.ID, &l.PasskeyID)
	})
	return l, webError("authenticate session", err)
}

// SignedIn holds the result of a new sign-in. Deliver Secret only as a
// secure HTTP-only cookie after a successful commit. It is never a bearer token.
type SignedIn struct {
	ID      pgtype.UUID
	Secret  string `json:"-"`
	Expires time.Time
}

func issuePasskeySession(ctx context.Context, tx pgx.Tx, origin string, user, key pgtype.UUID, d Device, previous string) (SignedIn, error) {
	if previous != "" {
		hash := sha256.Sum256([]byte(previous))
		if _, err := tx.Exec(ctx, `UPDATE public.sessions SET revoked=statement_timestamp()
            WHERE token_hash=$1 AND origin=$2 AND revoked IS NULL`, hash[:], origin); err != nil {
			return SignedIn{}, err
		}
	}
	result := SignedIn{Secret: rand.Text()}
	digest := sha256.Sum256([]byte(result.Secret))
	err := tx.QueryRow(ctx, `INSERT INTO public.sessions(user_id,passkey_id,passkey_verified_at,token_hash,origin,name,personal,expires)
        VALUES ($1,$2,statement_timestamp(),$3,$4,$5,$6,statement_timestamp()+CASE WHEN $6 THEN interval '2160 hours' ELSE interval '12 hours' END)
        RETURNING id,expires`, user, key, digest[:], origin, d.Name, d.Personal).Scan(&result.ID, &result.Expires)
	return result, err
}

// SignIn verifies a discoverable assertion against the active key and owner.
// A successful login updates the counter and replaces this browser's previous
// cookie in one transaction. Supply a validated device label.
func SignIn(ctx context.Context, db *pgxpool.Pool, site *passkey.Site, assertion passkey.Assertion, d Device, previous string) (SignedIn, error) {
	var result SignedIn
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var user, id pgtype.UUID
		var handle []byte
		var key passkey.Credential
		// Lock the account first, as for recovery. Read the counter in a new
		// statement so simultaneous assertions see the preceding commit.
		err := tx.QueryRow(ctx, `SELECT u.id,u.passkey_handle FROM public.users u JOIN public.passkeys k ON k.user_id=u.id
            WHERE k.credential_key=$1 AND k.rp=$2 AND u.disabled IS NULL AND k.revoked IS NULL FOR NO KEY UPDATE OF u`,
			assertion.ID(), site.RP()).Scan(&user, &handle)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT id,credential_key,public_key,sign_count,flags FROM public.passkeys
            WHERE user_id=$1 AND credential_key=$2 AND revoked IS NULL`, user, assertion.ID()).
			Scan(&id, &key.ID, &key.PublicKey, &key.Counter, &key.Flags)
		if err != nil {
			return err
		}
		next, ok := assertion.Verify(handle, key)
		if !ok {
			return ErrUnauthorized
		}
		if _, err = tx.Exec(ctx, `UPDATE public.passkeys SET sign_count=$2,flags=$3,last_used_at=statement_timestamp()
            WHERE id=$1`, id, next.Counter, next.Flags); err != nil {
			return err
		}
		result, err = issuePasskeySession(ctx, tx, site.Origin(), user, id, d, previous)
		return err
	})
	if err != nil {
		return SignedIn{}, webError("sign in", err)
	}
	return result, nil
}

// Register saves a verified key under the original enrollment grant.
// Supply the initiating browser's reauthenticated session ID for additions.
// Invitations and recovery issue a session. Adding a key preserves the
// current session and returns a zero [SignedIn]. No failure consumes a link.
func (e Enrollment) Register(ctx context.Context, db *pgxpool.Pool, site *passkey.Site, current pgtype.UUID, key passkey.Credential, name string, d Device, previous string) (SignedIn, error) {
	var result SignedIn
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := lockAccount(ctx, tx, e.user); err != nil {
			return err
		}
		if err := e.consume(ctx, tx, site.Origin(), current); err != nil {
			return err
		}
		var id pgtype.UUID
		err := tx.QueryRow(ctx, `INSERT INTO public.passkeys(user_id,rp,name,credential_key,public_key,sign_count,flags)
            VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (credential_key) DO NOTHING RETURNING id`,
			e.user, site.RP(), name, key.ID, key.PublicKey, key.Counter, key.Flags).Scan(&id)
		if err != nil || e.session.Valid {
			return err
		}
		result, err = issuePasskeySession(ctx, tx, site.Origin(), e.user, id, d, previous)
		return err
	})
	if err != nil {
		return SignedIn{}, webError("enroll passkey", err)
	}
	return result, nil
}
