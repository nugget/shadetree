package database_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestEventUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:11], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES('Example') RETURNING id),
        trip AS (INSERT INTO events(vehicle_id,kind,name,finished_on) SELECT id,'road_trip','Earlier',CURRENT_DATE FROM car RETURNING id,vehicle_id)
        INSERT INTO measurement_sets(vehicle_id,observed_on,event_id) SELECT vehicle_id,CURRENT_DATE+2,id FROM trip`); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Exec(ctx, "SELECT notes FROM events"); err == nil {
		t.Fatal("unexpected event access before upgrade")
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := app.QueryRow(ctx, `SELECT count(*)=1 FROM events e JOIN measurement_sets m ON m.event_id=e.id
        JOIN active_event_references r ON r.event_id=e.id WHERE e.name='Earlier' AND m.observed_on=e.finished_on+2`).Scan(&ok); err != nil || !ok {
		t.Fatalf("lost existing event or observation link: %v", err)
	}
	for _, q := range []string{
		"UPDATE events SET added_by=NULL WHERE false",
		"UPDATE logbook_entries SET changed_by=NULL WHERE false",
		"UPDATE media_attachments SET event_id=NULL WHERE false",
		"UPDATE media_attachments SET logbook_entry_id=NULL WHERE false",
		"UPDATE media_attachments SET expense_id=NULL WHERE false",
		"DELETE FROM events WHERE false",
		"DELETE FROM logbook_entries WHERE false",
	} {
		_, err := app.Exec(ctx, q)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Errorf("expected insufficient privileges for %s, got %v", q, err)
		}
	}
}
