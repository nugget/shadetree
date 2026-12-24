package database_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestPreferencesUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:16], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO users(username,preferences)
		VALUES ('existing','{"temperature_unit":"C","appearance":"light"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Exec(ctx, "SELECT preferences FROM users"); err == nil {
		t.Fatal("unexpected preference access before migration 0017")
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	var ok bool
	err = app.QueryRow(ctx, `SELECT
		(SELECT profile_picture IS NULL AND preferences='{"temperature_unit":"C","appearance":"light"}'::jsonb FROM users)
		AND (SELECT bool_and(
			has_column_privilege(attrelid,attnum,'SELECT') = (attname IN ('id','username','display_name','role','disabled','preferences','profile_picture','passkey_handle'))
			AND has_column_privilege(attrelid,attnum,'UPDATE') = (attname IN ('username','display_name','role','disabled','preferences','profile_picture'))
			AND has_column_privilege(attrelid,attnum,'INSERT') = (attname IN ('id','username','display_name','role')))
			FROM pg_attribute WHERE attrelid='public.users'::regclass AND attnum>0 AND NOT attisdropped)
		AND NOT has_table_privilege('public.users','DELETE')
		AND (SELECT bool_and(has_column_privilege(attrelid,attnum,'UPDATE') = (attname='revoked'))
			FROM pg_attribute WHERE attrelid='public.api_tokens'::regclass AND attnum>0 AND NOT attisdropped)`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("unexpected account grants or changes to stored preferences: %v", err)
	}
	if _, err := app.Exec(ctx, `UPDATE users SET preferences='{}'`); err == nil {
		t.Fatal("preference changes require an authenticated actor")
	}
	login := pgx.Identifier{a.Login}.Sanitize()
	for _, permission := range []string{"SELECT (preferences)", "UPDATE (preferences)", "SELECT (profile_picture)", "UPDATE (profile_picture)"} {
		if _, err := owner.Exec(ctx, "REVOKE "+permission+" ON users FROM "+login); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckAccess(ctx, app); err == nil {
			t.Errorf("startup accepted missing %s on users", permission)
		}
		if _, err := owner.Exec(ctx, "GRANT "+permission+" ON users TO "+login); err != nil {
			t.Fatal(err)
		}
	}
}
