package database_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestWheelUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:12], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES('Example') RETURNING id),
        rim AS (INSERT INTO wheels(name) VALUES('Track A') RETURNING id),
        tire AS (INSERT INTO tires(name) VALUES('Example A') RETURNING id),
        m AS (INSERT INTO tire_mountings(wheel_id,tire_id) SELECT rim.id,tire.id FROM rim,tire RETURNING id,wheel_id),
        readings AS (INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
            SELECT car.id,day,miles,'mi' FROM car CROSS JOIN (VALUES (CURRENT_DATE-2,100),(CURRENT_DATE-1,110)) r(day,miles)
            RETURNING id,vehicle_id,reading),
        c AS (INSERT INTO wheel_changes(vehicle_id,performed_on,odometer_reading_id)
            SELECT vehicle_id,CURRENT_DATE,id FROM readings WHERE reading=100 RETURNING id,vehicle_id)
        INSERT INTO wheel_installations(vehicle_id,position,wheel_id,tire_mounting_id,installed_change_id)
        SELECT c.vehicle_id,'right_front',m.wheel_id,m.id,c.id FROM m,c`); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Exec(ctx, "SELECT name FROM tires"); err == nil {
		t.Fatal("unexpected tire details before upgrade")
	}
	// Both observations predate installation. Check the old result and
	// keep the same links when the new view discounts those miles.
	if err := database.RunMigrations(ctx, app, versions[:13], discardLogger()); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := app.QueryRow(ctx, `SELECT known_miles=10 AND NOT incomplete FROM tire_mileage`).Scan(&ok); err != nil || !ok {
		t.Fatalf("expected ten miles before the bounds migration: %v", err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	if err := app.QueryRow(ctx, `SELECT count(*)=1 FROM tires t JOIN tire_mileage d ON d.tire_id=t.id
        JOIN wheel_installation_distances p ON p.tire_id=t.id
        JOIN odometer_readings a ON a.id=p.from_reading_id
        JOIN odometer_readings b ON b.id=p.through_reading_id
        WHERE t.name='Example A' AND d.installed AND d.incomplete AND d.known_km IS NULL AND p.position='right_front'
        AND a.reading=100 AND b.reading=110 AND p.distance_km IS NULL`).Scan(&ok); err != nil || !ok {
		t.Fatalf("lost existing tire or installation: %v", err)
	}
	for _, q := range []string{
		"UPDATE wheel_sets SET added_by=NULL WHERE false",
		"UPDATE tires SET changed_by=NULL WHERE false",
		"UPDATE tire_mountings SET tire_id=NULL WHERE false",
		"UPDATE wheel_changes SET vehicle_id=NULL WHERE false",
		"UPDATE wheel_installations SET wheel_id=NULL WHERE false",
		"UPDATE media_attachments SET tire_id=NULL WHERE false",
		"UPDATE media_attachments SET tire_mounting_id=NULL WHERE false",
		"DELETE FROM wheels WHERE false",
		"DELETE FROM wheel_installations WHERE false",
	} {
		_, err := app.Exec(ctx, q)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Errorf("expected insufficient privileges for %s, got %v", q, err)
		}
	}
}
