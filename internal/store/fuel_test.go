package store

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/validation"
)

// Exercise the constraints independently of the API's earlier link checks.
func TestPurchaseConstraints(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var car, other, meter, id pgtype.UUID
	err := db.QueryRow(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES ('Car') RETURNING id),
       other AS (INSERT INTO vehicles(display_name) VALUES ('Other') RETURNING id),
       meter AS (INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
           SELECT id,'2026-01-01',0,'mi' FROM car RETURNING id)
       INSERT INTO fuel_fills(vehicle_id,odometer_reading_id,filled_on,volume,volume_unit)
       SELECT car.id,meter.id,'2026-01-01',25,'L' FROM car,meter
       RETURNING vehicle_id,(SELECT id FROM other),odometer_reading_id,id`).Scan(&car, &other, &meter, &id)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		statement, constraint string
		args                  []any
	}{
		{"UPDATE fuel_fills SET vehicle_id=$1 WHERE id=$2", "fuel_fills_vehicle_reading_fkey", []any{other, id}},
		{`INSERT INTO fuel_fills(vehicle_id,odometer_reading_id,filled_on,volume,volume_unit)
            VALUES ($1,$2,'2026-01-02',1,'L')`, "fuel_fills_odometer_reading_id_key", []any{car, meter}},
		{"INSERT INTO media_attachments(fuel_fill_id,media_id) VALUES ($1,$2)", "media_attachments_media_id_fkey", []any{id, other}},
	} {
		_, err := db.Exec(ctx, tc.statement, tc.args...)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.ConstraintName != tc.constraint {
			t.Errorf("expected %s, got %v", tc.constraint, err)
		}
	}
}

func TestFillHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var actor, car pgtype.UUID
	err := db.QueryRow(ctx, `WITH tech AS (INSERT INTO users(username) VALUES ('operator') RETURNING id)
		INSERT INTO vehicles(display_name) VALUES ('Example') RETURNING (SELECT id FROM tech), id`).Scan(&actor, &car)
	if err != nil {
		t.Fatal(err)
	}

	// Read back after the rebrand. Neither the shared point nor the latest
	// station name should change what was recorded at an earlier visit.
	visits := decode[[]fuel.Fill](t, `[
		{"filled_on":"2025-01-01","volume":10.0000,"volume_unit":"gal_us",
		 "partial":true,"station":"Old Stop","brand":"Original","latitude":1.123456,"longitude":-1.654321},
		{"filled_on":"2025-02-01","volume":5.0000,"volume_unit":"gal_us","cost":0.0000,
		 "fuel_economy_reset":true,"station":"New Stop","brand":"Replacement","latitude":1.123456,"longitude":-1.654321},
		{"filled_on":"2025-03-01","volume":20.0000,"volume_unit":"L","cost":33.3300,"currency":"EUR",
		 "filled_at":"2025-03-01T00:00:00Z","time_zone":"UTC","partial":true,"fuel_economy_reset":true}
	]`)
	ids := make([]pgtype.UUID, len(visits))
	for i := range visits {
		visits[i].VehicleID = car
		var key pgtype.UUID
		if err := db.QueryRow(ctx, "SELECT uuidv7()").Scan(&key); err != nil {
			t.Fatal(err)
		}
		ids[i], err = CreateFill(ctx, db, actor, key, fuel.Purchase{Fill: visits[i]})
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range ids {
		got, _, err := FuelFill(ctx, db, id)
		if err != nil || encode(t, got) != encode(t, visits[i]) {
			t.Fatalf("visit %d changed on round trip: %v", i, err)
		}
	}
	entries, next, err := FillHistory(ctx, db, car, 0)
	if err != nil || len(entries) != 3 || next != nil || entries[0].ID != ids[2] ||
		encode(t, entries[0].UnitPrice) != "1.6665" || encode(t, entries[1].UnitPrice) != "0.0000" || entries[2].UnitPrice != nil {
		t.Fatalf("unexpected price history: %v", err)
	}
	var ok bool
	err = db.QueryRow(ctx, `SELECT
		(SELECT unit_price IS NULL FROM fuel_fill_prices WHERE fuel_fill_id=$1)
		AND (SELECT unit_price=0 AND currency IS NULL FROM fuel_fill_prices WHERE fuel_fill_id=$2)
		AND (SELECT unit_price=1.6665 AND currency='EUR' FROM fuel_fill_prices WHERE fuel_fill_id=$3)`,
		ids[0], ids[1], ids[2]).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("unknown, zero or fractional price changed: %v", err)
	}
}

// A previous version accepted this bad date. A retry recovers the original
// receipt without writing another row or applying today's entry rules.
func TestReplayBeforeTimeValidation(t *testing.T) {
	t.Parallel()
	for _, input := range []string{
		`{"filled_on":"2026-01-01","filled_at":"1999-01-01T12:00:00Z","volume":25,"volume_unit":"L"}`,
		`{"filled_on":"0026-01-01","volume":25,"volume_unit":"L"}`,
	} {
		checkPriorFillReceipt(t, input)
	}
}

func checkPriorFillReceipt(t *testing.T, input string) {
	t.Helper()
	db := dbtest.NewPool(t)
	ctx := t.Context()
	var actor, car, key, next pgtype.UUID
	err := db.QueryRow(ctx, `WITH tech AS (INSERT INTO users(username) VALUES ('operator') RETURNING id)
		INSERT INTO vehicles(display_name) VALUES ('Example') RETURNING (SELECT id FROM tech), id, uuidv7(), uuidv7()`).Scan(&actor, &car, &key, &next)
	if err != nil {
		t.Fatal(err)
	}
	p := decode[fuel.Purchase](t, input)
	p.VehicleID = car
	id, err := database.CreateRecord(ctx, db, actor, key, "POST /api/v1/fuel-fills", p, func(tx pgx.Tx, id pgtype.UUID) error {
		_, err := tx.Exec(ctx, fillInsert, fillArgs(id, p.Fill)...)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if replay, err := CreateFill(ctx, db, actor, key, p); err != nil || replay != id {
		t.Fatalf("lost previous receipt: %v", err)
	}
	var detail validation.Error
	if _, err := CreateFill(ctx, db, actor, next, p); !errors.As(err, &detail) {
		t.Fatalf("expected a new purchase to fail date validation: %v", err)
	}
}
