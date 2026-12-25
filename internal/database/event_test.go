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
		"UPDATE event_vehicles SET vehicle_id=NULL WHERE false",
		"UPDATE event_vehicles SET event_id=NULL WHERE false",
		"DELETE FROM event_vehicles WHERE false",
		"UPDATE event_odometer_readings SET role=NULL WHERE false",
		"DELETE FROM event_odometer_readings WHERE false",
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

// Upgrade the last single-vehicle schema with both retained and withdrawn
// events. Their original checkpoints must keep their visibility and owners.
func TestEventParticipantsUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:26], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO users(username) VALUES ('recorder');
        SELECT set_config('shadetree.user_id',(SELECT id::text FROM users WHERE username='recorder'),true);
        WITH car AS (INSERT INTO vehicles(display_name) VALUES ('Example') RETURNING id),
        meters AS (INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
            SELECT id,CURRENT_DATE,n,'mi' FROM car CROSS JOIN generate_series(1,4) n RETURNING id,vehicle_id,reading)
        INSERT INTO events(id,vehicle_id,kind,name,started_on,odometer_in_id,odometer_out_id,deleted)
        SELECT CASE WHEN a.reading=1 THEN '00000000-0000-0000-0000-000000000011'::uuid
                    ELSE '00000000-0000-0000-0000-000000000012'::uuid END,
            a.vehicle_id,'road_trip','Same name',CURRENT_DATE,a.id,b.id,CASE WHEN a.reading=3 THEN now() END
            FROM meters a JOIN meters b ON b.reading=a.reading+1 WHERE a.reading IN (1,3);
        INSERT INTO logbook_entries(vehicle_id,event_id,occurred_on)
            SELECT vehicle_id,id,started_on FROM events WHERE deleted IS NULL;`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := app.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(
        p.added=e.added AND p.changed=e.changed AND p.added_by=e.added_by AND p.changed_by=e.changed_by
        AND p.planned IS NULL AND p.attended IS NULL AND p.notes=''
        AND i.added_by=e.added_by AND o.changed_by=e.changed_by AND a.origin IS NULL AND b.origin IS NULL
        AND a.reading=CASE WHEN e.deleted IS NULL THEN 1 ELSE 3 END AND b.reading=a.reading+1)
        AND EXISTS(SELECT FROM events WHERE id='00000000-0000-0000-0000-000000000012' AND deleted IS NOT NULL)
        AND (SELECT count(*)=2 FROM active_reading_references WHERE reading_id IS NOT NULL)
        AND EXISTS(SELECT FROM logbook_entries WHERE event_id='00000000-0000-0000-0000-000000000011')
        FROM events e JOIN event_vehicles p ON p.event_id=e.id
        JOIN event_odometer_readings i ON i.event_id=p.event_id AND i.vehicle_id=p.vehicle_id AND i.role='start'
        JOIN event_odometer_readings o ON o.event_id=p.event_id AND o.vehicle_id=p.vehicle_id AND o.role='finish'
        JOIN odometer_readings a ON a.id=i.odometer_reading_id JOIN odometer_readings b ON b.id=o.odometer_reading_id`).Scan(&ok); err != nil || !ok {
		t.Fatalf("lost event identity, attribution or checkpoints: %v", err)
	}
}

func TestEventReadingConstraints(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(t.Context(), `INSERT INTO vehicles(display_name) VALUES ('Car'),('Trailer');
        INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
            SELECT id,CURRENT_DATE,n,'mi' FROM vehicles CROSS JOIN generate_series(1,2) n;
        INSERT INTO events(kind,name) VALUES ('track_day','Example');
        INSERT INTO event_vehicles(event_id,vehicle_id) SELECT e.id,v.id FROM events e CROSS JOIN vehicles v WHERE v.display_name='Car';
        INSERT INTO event_odometer_readings(event_id,vehicle_id,odometer_reading_id,role)
            SELECT p.event_id,p.vehicle_id,r.id,'start' FROM event_vehicles p JOIN odometer_readings r USING(vehicle_id) WHERE r.reading=1`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, participant, meter, role, state string }{
		{"vehicle mismatch", "Car", "Trailer", "finish", "23503"},
		{"missing participant", "Trailer", "Trailer", "finish", "23503"},
		{"duplicate boundary", "Car", "Car", "start", "23505"},
		{"unknown role", "Car", "Car", "during", "23514"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := db.Exec(t.Context(), `INSERT INTO event_odometer_readings(event_id,vehicle_id,odometer_reading_id,role)
                SELECT e.id,v.id,r.id,$3 FROM events e CROSS JOIN vehicles v CROSS JOIN odometer_readings r
                JOIN vehicles car ON car.id=r.vehicle_id
                WHERE v.display_name=$1 AND car.display_name=$2 AND r.reading=2`, tc.participant, tc.meter, tc.role)
			var pe *pgconn.PgError
			if !errors.As(err, &pe) || pe.Code != tc.state {
				t.Fatalf("expected SQLSTATE %s, got %v", tc.state, err)
			}
		})
	}
}
