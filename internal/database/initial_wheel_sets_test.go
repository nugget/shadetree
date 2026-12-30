package database_test

import (
	"slices"
	"testing"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestInitialWheelSetsUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:33], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO vehicles(display_name, retired_on, deleted) VALUES
		('Bare', NULL, NULL), ('Equipped', NULL, NULL), ('Retired', CURRENT_DATE, NULL),
		('Sold set', NULL, NULL), ('Lost set', NULL, NULL), ('Withdrawn', NULL, now());
		INSERT INTO wheel_sets(vehicle_id, name, disposed_on, deleted)
		SELECT id, 'Original', CASE WHEN display_name='Sold set' THEN CURRENT_DATE END,
			CASE WHEN display_name='Lost set' THEN now() END
		FROM vehicles WHERE display_name IN ('Equipped', 'Sold set', 'Lost set');
		INSERT INTO wheel_sets(name) VALUES ('Unassigned')`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	var assignments []string
	err = app.QueryRow(ctx, `SELECT array_agg(v.display_name || '/' || s.name ORDER BY v.display_name COLLATE "C")
		FROM wheel_sets s JOIN vehicles v ON v.id=s.vehicle_id
		WHERE s.deleted IS NULL AND s.disposed_on IS NULL`).Scan(&assignments)
	want := []string{"Bare/Road wheels", "Equipped/Original", "Lost set/Road wheels", "Retired/Road wheels", "Sold set/Road wheels"}
	if err != nil || !slices.Equal(assignments, want) {
		t.Fatalf("active sets = %v, want %v, error %v", assignments, want, err)
	}
	var intact bool
	err = app.QueryRow(ctx, `SELECT count(*) = 8 AND count(*) FILTER (WHERE name='Original') = 3
		AND count(*) FILTER (WHERE vehicle_id IS NULL AND name='Unassigned') = 1
		AND count(*) FILTER (WHERE name='Road wheels' AND acquired_on IS NULL AND description IS NULL AND added_by IS NULL) = 4
		AND NOT EXISTS (SELECT FROM wheels) AND NOT EXISTS (SELECT FROM wheel_changes)
		FROM wheel_sets`).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("upgrade lost old records or invented equipment or history: %v", err)
	}
}
