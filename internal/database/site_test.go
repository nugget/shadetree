package database_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestSiteUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:19], discardLogger()); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := owner.QueryRow(ctx, `UPDATE site_settings SET name='Example',time_zone='UTC',registration_warning_days=0 RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	var ok bool
	err = app.QueryRow(ctx, `SELECT id::text=$1 AND name='Example' AND time_zone='UTC' AND registration_warning_days=0
        AND short_name IS NULL AND logo IS NULL AND NOT has_any_column_privilege('site_settings','INSERT')
        AND NOT has_table_privilege('site_settings','DELETE') AND NOT has_column_privilege('site_settings','id','UPDATE')
        AND NOT has_column_privilege('site_settings','changed_by','UPDATE') FROM site_settings`, id).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("settings or grants after upgrade: %v", err)
	}
	if _, err := app.Exec(ctx, "UPDATE site_settings SET name=NULL"); err == nil {
		t.Fatal("unattributed change succeeded")
	}
	login := pgx.Identifier{a.Login}.Sanitize()
	for _, grant := range []string{"SELECT (phone)", "UPDATE (logo)"} {
		if _, err := owner.Exec(ctx, "REVOKE "+grant+" ON site_settings FROM "+login); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckAccess(ctx, app); err == nil {
			t.Errorf("startup accepted missing %s", grant)
		}
		if _, err := owner.Exec(ctx, "GRANT "+grant+" ON site_settings TO "+login); err != nil {
			t.Fatal(err)
		}
	}
}
