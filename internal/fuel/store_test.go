package fuel

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/vehicle"
)

// Exercise a single submission with an optional new meter observation and
// a receipt already uploaded to the archive. The HTTP contract is still open.
type purchase struct {
	Fill      Fill                     `json:"fill"`
	Reading   *vehicle.OdometerReading `json:"reading,omitempty"`
	ReceiptID *pgtype.UUID             `json:"receipt_id,omitempty"`
}

func submit(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, p purchase) (pgtype.UUID, error) {
	f := p.Fill
	if err := f.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	if p.Reading != nil {
		if f.OdometerReadingID != nil {
			return pgtype.UUID{}, errors.New("supply either a new or existing reading")
		}
		if err := p.Reading.Validate(); err != nil {
			return pgtype.UUID{}, err
		}
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/fuel-fills", p, func(tx pgx.Tx, id pgtype.UUID) error {
		if r := p.Reading; r != nil {
			var meter pgtype.UUID
			err := tx.QueryRow(ctx, `INSERT INTO odometer_readings
				(vehicle_id,observed_on,reading,unit,observed_at,time_zone)
				VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
				r.VehicleID, r.ObservedOn, r.Reading, r.Unit, r.ObservedAt, r.TimeZone).Scan(&meter)
			if err != nil {
				return fmt.Errorf("save meter reading: %w", err)
			}
			f.OdometerReadingID = &meter
		}
		_, err := tx.Exec(ctx, `INSERT INTO fuel_fills
			(id,vehicle_id,odometer_reading_id,filled_on,filled_at,time_zone,volume,volume_unit,
			 cost,currency,partial,fuel_economy_reset,fuel_grade,station,brand,latitude,longitude,
			 location_accuracy_m,location_source,temperature_c,elevation_m,payment_source,
			 payment_wallet,card_present,notes)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25)`,
			id, f.VehicleID, f.OdometerReadingID, f.FilledOn, f.FilledAt, f.TimeZone, f.Volume, f.VolumeUnit,
			f.Cost, f.Currency, f.Partial, f.FuelEconomyReset, f.FuelGrade, f.Station, f.Brand, f.Latitude, f.Longitude,
			f.LocationAccuracyM, f.LocationSource, f.TemperatureC, f.ElevationM, f.PaymentSource,
			f.PaymentWallet, f.CardPresent, f.Notes)
		if err != nil {
			return fmt.Errorf("save fill: %w", err)
		}
		if p.ReceiptID != nil {
			_, err := tx.Exec(ctx, "INSERT INTO media_attachments(fuel_fill_id,media_id) VALUES ($1,$2)", id, p.ReceiptID)
			if err != nil {
				return fmt.Errorf("attach receipt: %w", err)
			}
		}
		return nil
	})
}

func load(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (Fill, error) {
	var f Fill
	// Read numeric in text format so a zero retains the column scale.
	formats := pgx.QueryResultFormatsByOID{pgtype.NumericOID: pgx.TextFormatCode}
	err := db.QueryRow(ctx, `SELECT vehicle_id,odometer_reading_id,filled_on,filled_at,time_zone,volume,volume_unit,
		cost,currency,partial,fuel_economy_reset,fuel_grade,station,brand,latitude,longitude,
		location_accuracy_m,location_source,temperature_c,elevation_m,payment_source,payment_wallet,card_present,notes
		FROM fuel_fills f WHERE id=$1 AND deleted IS NULL
		AND EXISTS (SELECT FROM vehicles v WHERE v.id=f.vehicle_id AND v.deleted IS NULL)`, formats, id).Scan(
		&f.VehicleID, &f.OdometerReadingID, &f.FilledOn, &f.FilledAt, &f.TimeZone, &f.Volume, &f.VolumeUnit,
		&f.Cost, &f.Currency, &f.Partial, &f.FuelEconomyReset, &f.FuelGrade, &f.Station, &f.Brand, &f.Latitude, &f.Longitude,
		&f.LocationAccuracyM, &f.LocationSource, &f.TemperatureC, &f.ElevationM, &f.PaymentSource, &f.PaymentWallet,
		&f.CardPresent, &f.Notes)
	if f.FilledAt != nil {
		*f.FilledAt = f.FilledAt.UTC()
	}
	return f, err
}

func TestPurchase(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var actor, receipt, key, other pgtype.UUID
	err := db.QueryRow(ctx, `WITH
		tech AS (INSERT INTO users(username) VALUES ('operator') RETURNING id),
		car AS (INSERT INTO vehicles(id,display_name,odometer_unit)
			VALUES ('00000000-0000-0000-0000-000000000002','Example','mi')),
		another AS (INSERT INTO vehicles(display_name) VALUES ('Other') RETURNING id),
		doc AS (INSERT INTO media(content_type,content) VALUES ('text/plain','synthetic') RETURNING id)
		SELECT tech.id, doc.id, uuidv7(), another.id FROM tech, doc, another`).Scan(&actor, &receipt, &key, &other)
	if err != nil {
		t.Fatal(err)
	}

	// The pump, vehicle and card each supply independent facts. The local
	// purchase day differs from the date of the same instant in UTC.
	f := decode[Fill](t, `{
		"vehicle_id":"00000000-0000-0000-0000-000000000002","filled_on":"2026-01-01",
		"filled_at":"2026-01-02T06:10:00Z","time_zone":"-08:00","volume":25.0000,"volume_unit":"L",
		"cost":42.5000,"currency":"CAD","fuel_grade":"Premium","station":"Example Stop","brand":"First",
		"latitude":0.000000,"longitude":0.000000,"location_accuracy_m":2.50,"location_source":"photo",
		"temperature_c":-3.25,"elevation_m":-1.50,"payment_source":"Travel card",
		"payment_wallet":"Example wallet","card_present":false,"notes":"Synthetic example"
	}`)
	meter := decode[vehicle.OdometerReading](t, `{"observed_on":"2026-01-01","reading":12345.6000,"unit":"mi"}`)
	meter.VehicleID = f.VehicleID
	p := purchase{Fill: f, Reading: &meter, ReceiptID: &receipt}

	// Fail after writing the new observation, and again after writing the fill.
	// Reusing the key for the corrected purchase must still work.
	wrongCar := f
	wrongCar.VehicleID = other
	for _, tt := range []struct {
		name       string
		bad        purchase
		constraint string
	}{
		{"wrong vehicle", purchase{Fill: wrongCar, Reading: &meter}, "fuel_fills_vehicle_reading_fkey"},
		{"missing receipt", purchase{Fill: f, Reading: &meter, ReceiptID: &other}, "media_attachments_media_id_fkey"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := submit(t.Context(), db, actor, key, tt.bad)
			var pe *pgconn.PgError
			if !errors.As(err, &pe) || pe.ConstraintName != tt.constraint {
				t.Fatalf("expected %s, got %v", tt.constraint, err)
			}
			checkCounts(t, db, 0)
		})
	}
	id, err := submit(ctx, db, actor, key, p)
	if err != nil {
		t.Fatal(err)
	}
	if retry, err := submit(ctx, db, actor, key, p); err != nil || retry != id {
		t.Fatalf("retry failed to return original fill: %v", err)
	}
	changed := p
	changed.ReceiptID = nil
	if _, err := submit(ctx, db, actor, key, changed); err == nil {
		t.Fatal("accepted changed evidence with the original key")
	}
	checkCounts(t, db, 1)
	var reading pgtype.UUID
	var ok bool
	err = db.QueryRow(ctx, `SELECT r.id, r.unit='mi' AND r.reading=12345.60
		AND price.currency='CAD' AND price.volume_unit='L' AND price.unit_price=1.7000
		AND a.media_id=$2 AND a.added_by=$3 AND f.added_by=$3 AND r.added_by=$3
		FROM fuel_fills f JOIN odometer_readings r ON r.id=f.odometer_reading_id
		JOIN fuel_fill_prices price ON price.fuel_fill_id=f.id
		JOIN media_attachments a ON a.fuel_fill_id=f.id WHERE f.id=$1`, id, receipt, actor).Scan(&reading, &ok)
	if err != nil || !ok {
		t.Fatalf("original units, price, attachment or attribution changed: %v", err)
	}
	f.OdometerReadingID = &reading
	got, err := load(ctx, db, id)
	if err != nil || encode(t, got) != encode(t, f) {
		t.Fatalf("fuel purchase changed on round trip: %v", err)
	}
	_, err = submit(ctx, db, actor, other, purchase{Fill: f})
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.ConstraintName != "fuel_fills_odometer_reading_id_key" {
		t.Fatalf("expected a unique reading per purchase, got %v", err)
	}
	checkCounts(t, db, 1)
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
	visits := decode[[]Fill](t, `[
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
		ids[i], err = submit(ctx, db, actor, key, purchase{Fill: visits[i]})
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range ids {
		got, err := load(ctx, db, id)
		if err != nil || encode(t, got) != encode(t, visits[i]) {
			t.Fatalf("visit %d changed on round trip: %v", i, err)
		}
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

func checkCounts(t *testing.T, db *pgxpool.Pool, want int) {
	t.Helper()
	var counts [4]int
	err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM fuel_fills),
		(SELECT count(*) FROM odometer_readings), (SELECT count(*) FROM media_attachments),
		(SELECT count(*) FROM api_writes)`).Scan(&counts[0], &counts[1], &counts[2], &counts[3])
	if err != nil || counts != [4]int{want, want, want, want} {
		t.Fatalf("transaction counts %v, wanted %d of each: %v", counts, want, err)
	}
}
