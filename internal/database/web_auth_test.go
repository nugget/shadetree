package database_test

import (
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestWebAuthUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:17], discardLogger()); err != nil {
		t.Fatal(err)
	}
	editor, err := store.AddUser(ctx, app, "editor", store.Member)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddUser(ctx, app, "other", store.Viewer); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(ctx, app, "editor", "integration", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	admin := dbtest.OpenPool(t, a.AdminURL)
	if _, err := admin.Exec(ctx, "REVOKE "+a.Owner+" FROM "+a.Login); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Authenticate(ctx, app, token); err != nil || got != editor {
		t.Fatalf("existing token or role changed: %v", err)
	}
	var ok bool
	err = app.QueryRow(ctx, `SELECT count(DISTINCT passkey_handle)=2 AND bool_and(octet_length(passkey_handle)=32)
		AND NOT EXISTS (SELECT FROM passkeys) AND NOT EXISTS (SELECT FROM sessions)
		AND NOT EXISTS (SELECT FROM provisioning_tokens) FROM users`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("unexpected browser access after upgrade: %v", err)
	}
	for _, query := range []string{
		"UPDATE users SET passkey_handle=NULL",
		"UPDATE passkeys SET public_key=NULL",
		"UPDATE passkeys SET user_id=NULL",
		"UPDATE sessions SET user_id=NULL",
		"UPDATE sessions SET passkey_id=NULL",
		"UPDATE sessions SET passkey_verified_at=now()",
		"UPDATE sessions SET token_hash=NULL",
		"UPDATE sessions SET expires=NULL",
		"INSERT INTO provisioning_tokens(expires) VALUES (now())",
		"UPDATE provisioning_tokens SET recovery=true",
		"UPDATE provisioning_tokens SET issued_by=NULL",
		"UPDATE provisioning_tokens SET token_hash=NULL",
		"DELETE FROM provisioning_tokens",
		"DELETE FROM passkeys",
		"DELETE FROM sessions",
	} {
		_, err := app.Exec(ctx, query)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("expected permission denial for %q, got %v", query, err)
		}
	}
}

func TestAdminLinkUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:20], discardLogger()); err != nil {
		t.Fatal(err)
	}
	user, err := store.AddUser(ctx, app, "reader", store.Viewer)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://garage.example"
	const secret = "synthetic-invitation"
	digest := sha256.Sum256([]byte(secret))
	var id pgtype.UUID
	if err := owner.QueryRow(ctx, `INSERT INTO provisioning_tokens(user_id,token_hash,origin,recovery)
        VALUES ($1,$2,$3,false) RETURNING id`, user.ID, digest[:], origin).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	profile, version, err := store.User(ctx, app, user.ID)
	if err != nil || profile.PendingLink == nil || profile.PendingLink.ID != id || profile.PendingLink.IssuedBy != nil {
		t.Fatalf("pre-upgrade CLI invitation changed: %v", err)
	}
	if _, err := store.LinkEnrollment(ctx, app, origin, secret); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "UPDATE provisioning_tokens SET expires=now() WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	profile, current, err := store.User(ctx, app, user.ID)
	if err != nil || profile.PendingLink != nil || version == current {
		t.Fatalf("expired link still current: %v", err)
	}
	if _, err := store.LinkEnrollment(ctx, app, origin, secret); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("expired link returned %v", err)
	}
}

func TestSessionOwnershipUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:18], discardLogger()); err != nil {
		t.Fatal(err)
	}
	user, err := store.AddUser(ctx, app, "editor", store.Member)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.AddUser(ctx, app, "other", store.Viewer)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://garage.example"
	var key, session pgtype.UUID
	if err := app.QueryRow(ctx, `INSERT INTO passkeys (user_id,rp,name,credential_key,public_key,sign_count,flags)
		VALUES ($1,'garage.example','Synthetic','key','public',0,5) RETURNING id`, user.ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"revoked", "active"} {
		digest := sha256.Sum256([]byte(name))
		err = owner.QueryRow(ctx, `INSERT INTO sessions (passkey_id,token_hash,origin,name,personal,added,expires,revoked)
			VALUES ($1,$2,$3,$4,false,now()-interval '10 minutes',now()+interval '1 hour',
				CASE WHEN $4='revoked' THEN now() END) RETURNING id`, key, digest[:], origin, name).Scan(&session)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	admin := dbtest.OpenPool(t, a.AdminURL)
	if _, err := admin.Exec(ctx, "REVOKE "+a.Owner+" FROM "+a.Login); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	err = app.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(user_id=$1 AND passkey_id=$2
		AND passkey_verified_at IS NOT DISTINCT FROM added AND (revoked IS NOT NULL)=(name='revoked'))
		FROM sessions`, user.ID, key).Scan(&preserved)
	if err != nil || !preserved {
		t.Fatalf("session history changed on upgrade: %v", err)
	}
	login, err := store.AuthenticateSession(ctx, app, origin, "active", session)
	if err != nil || login.Actor != user || login.PasskeyID != key || login.ID != session {
		t.Fatalf("existing session lost its owner or credential: %v", err)
	}
	if _, err := store.AdditionalEnrollment(ctx, app, login); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("upgrade refreshed the verification window: %v", err)
	}
	if _, err := store.AuthenticateSession(ctx, app, origin, "revoked", pgtype.UUID{}); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("revocation lost on upgrade: %v", err)
	}
	for _, tc := range []struct {
		name                string
		account, credential pgtype.UUID
		code                string
	}{
		{"different owner", other.ID, key, "23503"},
		{"missing owner", pgtype.UUID{}, key, "23502"},
		{"missing credential", user.ID, pgtype.UUID{}, "23502"},
	} {
		digest := sha256.Sum256([]byte(tc.name))
		_, err := app.Exec(ctx, `INSERT INTO sessions (user_id,passkey_id,token_hash,origin,name,personal,expires)
			VALUES ($1,$2,$3,$4,'test',false,now()+interval '1 hour')`, tc.account, tc.credential, digest[:], origin)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != tc.code {
			t.Errorf("%s: expected SQLSTATE %s, got %v", tc.name, tc.code, err)
		}
	}
}
