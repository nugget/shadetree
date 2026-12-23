package database_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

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
		"UPDATE sessions SET token_hash=NULL",
		"UPDATE sessions SET expires=NULL",
		"INSERT INTO provisioning_tokens DEFAULT VALUES",
		"UPDATE provisioning_tokens SET recovery=true",
		"UPDATE provisioning_tokens SET revoked=now()",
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
