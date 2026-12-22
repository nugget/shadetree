package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/vehicle"
)

func TestConcurrentVehicleWrites(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var actor, key pgtype.UUID
	if err := db.QueryRow(ctx, "INSERT INTO users(username,is_admin) VALUES ('editor',true) RETURNING id,uuidv7()").Scan(&actor, &key); err != nil {
		t.Fatal(err)
	}
	var ids [4]pgtype.UUID
	var results [4]error
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range ids {
		wg.Go(func() {
			<-start
			ids[i], results[i] = CreateVehicle(ctx, db, actor, key, vehicle.Vehicle{DisplayName: "Example"})
		})
	}
	close(start)
	wg.Wait()
	for i, id := range ids {
		if results[i] != nil || id != ids[0] || !id.Valid {
			t.Fatalf("concurrent create %d: %v", i, results[i])
		}
	}
	var count int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM vehicles").Scan(&count); err != nil || count != 1 {
		t.Fatal("concurrent retry created extra vehicles")
	}
	_, version, err := VehicleProfile(ctx, db, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	start = make(chan struct{})
	names := []string{"First", "Second"}
	for i, name := range names {
		wg.Go(func() {
			<-start
			results[i] = ReplaceVehicle(ctx, db, actor, ids[0], version, vehicle.Vehicle{DisplayName: name})
		})
	}
	close(start)
	wg.Wait()
	winner := 0
	if results[0] != nil {
		winner = 1
	}
	if results[winner] != nil || !errors.Is(results[1-winner], ErrStaleProfile) {
		t.Fatalf("expected one successful update and one conflict, got %v and %v", results[0], results[1])
	}
	got, _, err := VehicleProfile(ctx, db, ids[0])
	if err != nil || got.DisplayName != names[winner] {
		t.Fatal("profile does not match successful edit")
	}
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	d := json.NewDecoder(strings.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func encode(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func insertReading(ctx context.Context, tx pgx.Tx, r vehicle.OdometerReading) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := r.Validate(); err != nil {
		return id, err
	}
	err := tx.QueryRow(ctx, `INSERT INTO odometer_readings
		(vehicle_id, observed_on, reading, unit, observed_at, time_zone)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
		r.VehicleID, r.ObservedOn, r.Reading, r.Unit, r.ObservedAt, r.TimeZone).Scan(&id)
	return id, err
}

func loadReading(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.OdometerReading, error) {
	var r vehicle.OdometerReading
	// The binary decoder loses the scale of zero. Read the fixed four places.
	formats := pgx.QueryResultFormatsByOID{pgtype.NumericOID: pgx.TextFormatCode}
	err := db.QueryRow(ctx, `SELECT r.vehicle_id, r.observed_on, r.reading, r.unit, r.observed_at, r.time_zone
		FROM odometer_readings r JOIN vehicles v ON v.id=r.vehicle_id
		WHERE r.id=$1 AND r.deleted IS NULL AND v.deleted IS NULL`, formats, id).Scan(
		&r.VehicleID, &r.ObservedOn, &r.Reading, &r.Unit, &r.ObservedAt, &r.TimeZone)
	if r.ObservedAt != nil {
		*r.ObservedAt = r.ObservedAt.UTC()
	}
	return r, err
}

func TestVehicleHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var actor, car, trailer pgtype.UUID
	if err := db.QueryRow(ctx, "INSERT INTO users(username) VALUES ('technician') RETURNING id").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	v := decode[vehicle.Vehicle](t, `{
		"display_name":"Example car","vehicle_type":"car","make":"Example","model":"Test",
		"trim":"Sport","model_year":2021,"vin":"synthetic","manufacturer_serial":"sample",
		"first_in_service_on":"2021-05-05","notes":"Replacement meter",
		"acquired_on":"2025-02-01","plate":"sample","odometer_unit":"mi"
	}`)
	start := decode[vehicle.OdometerReading](t, `{"observed_on":"2025-02-01","reading":0.0000,"unit":"mi"}`)
	// Reserve the vehicle identity first. Its acquisition reading and the
	// reference back to that reading must commit together.
	err := database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		const create = "INSERT INTO vehicles(display_name) VALUES ($1) RETURNING id"
		if err := tx.QueryRow(ctx, create, "Trailer").Scan(&trailer); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, create, v.DisplayName).Scan(&car); err != nil {
			return err
		}
		start.VehicleID = car
		id, err := insertReading(ctx, tx, start)
		if err != nil {
			return err
		}
		v.OdometerInID = &id
		return saveProfile(ctx, tx, car, v)
	})
	if err != nil {
		t.Fatal(err)
	}
	minimal, _, err := VehicleProfile(ctx, db, trailer)
	if err != nil || encode(t, minimal) != `{"display_name":"Trailer"}` {
		t.Fatalf("optional trailer data changed: %v", err)
	}
	checkProfile := func() {
		t.Helper()
		got, _, err := VehicleProfile(ctx, db, car)
		if err != nil || encode(t, got) != encode(t, v) {
			t.Fatalf("profile changed on round trip: %v", err)
		}
	}
	checkProfile()

	finish := decode[vehicle.OdometerReading](t, `{"observed_on":"2026-03-01","reading":12345.6789,
		"unit":"km","observed_at":"2026-03-02T05:15:00.123456Z","time_zone":"-06:00"}`)
	finish.VehicleID = car
	v.RetiredOn = &finish.ObservedOn
	v.OdometerUnit = &finish.Unit
	err = database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		id, err := insertReading(ctx, tx, finish)
		if err != nil {
			return err
		}
		v.OdometerOutID = &id
		return saveProfile(ctx, tx, car, v)
	})
	if err != nil {
		t.Fatal(err)
	}

	// A later report at the same mileage must leave the retirement link alone.
	other := decode[vehicle.OdometerReading](t, `{"observed_on":"2026-03-03","reading":12345.6789,
		"unit":"km","observed_at":"2026-03-03T00:00:00Z","time_zone":"UTC"}`)
	other.VehicleID = car
	var later pgtype.UUID
	err = database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		var err error
		later, err = insertReading(ctx, tx, other)
		return err
	})
	if err != nil || later == *v.OdometerOutID {
		t.Fatalf("independent observation: %v", err)
	}
	checkProfile()
	for _, checkpoint := range []struct {
		name string
		id   pgtype.UUID
		want vehicle.OdometerReading
	}{
		{"acquisition", *v.OdometerInID, start},
		{"retirement", *v.OdometerOutID, finish},
		{"independent", later, other},
	} {
		got, err := loadReading(ctx, db, checkpoint.id)
		if err != nil || encode(t, got) != encode(t, checkpoint.want) {
			t.Fatalf("%s reading changed on round trip: %v", checkpoint.name, err)
		}
	}
	var ok bool
	err = db.QueryRow(ctx, `SELECT
		(SELECT count(*)=1 AND bool_and(id=$1) FROM vehicles WHERE retired_on IS NULL AND deleted IS NULL)
		AND (SELECT added_by=$2 AND changed_by=$2 FROM vehicles WHERE id=$3)
		AND (SELECT count(*)=3 AND bool_and(added_by IS NOT DISTINCT FROM $2)
			FROM odometer_readings WHERE vehicle_id=$3)`, trailer, actor, car).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("active fleet or attribution changed: %v", err)
	}

	t.Run("reject another vehicle's checkpoints and roll back the reading", func(t *testing.T) {
		for _, constraint := range []string{"vehicles_odometer_in_fkey", "vehicles_odometer_out_fkey"} {
			bad := minimal
			err := database.Write(t.Context(), db, actor, func(tx pgx.Tx) error {
				id, err := insertReading(t.Context(), tx, other)
				if err != nil {
					return err
				}
				if constraint == "vehicles_odometer_in_fkey" {
					bad.OdometerInID = &id
				} else {
					bad.OdometerOutID = &id
				}
				return saveProfile(t.Context(), tx, trailer, bad)
			})
			var pe *pgconn.PgError
			if !errors.As(err, &pe) || pe.Code != "23503" || pe.ConstraintName != constraint {
				t.Fatalf("expected %s, got %v", constraint, err)
			}
		}
		var count int
		if err := db.QueryRow(t.Context(), "SELECT count(*) FROM odometer_readings").Scan(&count); err != nil || count != 3 {
			t.Fatalf("rolled back readings remain: %v, count %d", err, count)
		}
	})

	if err := database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE vehicles SET deleted=now() WHERE id=$1", car)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := VehicleProfile(ctx, db, car); !errors.Is(err, ErrVehicleNotFound) {
		t.Fatalf("withdrawn profile: %v", err)
	}
	if _, err := loadReading(ctx, db, *v.OdometerInID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("withdrawn vehicle's history: %v", err)
	}
	if err := database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE vehicles SET deleted=NULL WHERE id=$1", car)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	checkProfile()
	if restored, err := loadReading(ctx, db, *v.OdometerInID); err != nil || encode(t, restored) != encode(t, start) {
		t.Fatalf("restored vehicle lost its acquisition reading: %v", err)
	}
}
