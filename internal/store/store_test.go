package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/decimal"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

func TestStore(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO vehicles (id, name, model_year, make, model, distance_unit, volume_unit, deleted_at)
		OVERRIDING SYSTEM VALUE VALUES
			(1, 'b roadster', 1999, 'Example', 'Roadster', 'mi', 'us_gal', NULL),
			(2, 'A Hauler', NULL, '', '', 'km', 'l', NULL),
			(3, 'Sold car', NULL, '', '', 'mi', 'us_gal', now());
		-- Rows are out of order so that the result's order comes from Fills.
		-- Fills 13 and 14 share an odometer reading, and 15 and 16 share a
		-- reading and a time.
		INSERT INTO fuel_logs (id, vehicle_id, filled_at, odometer, volume, unit_price, cost_cents, partial,
			follows_missed_fill, fuel_grade, station, notes, import_source, deleted_at)
		OVERRIDING SYSTEM VALUE VALUES
			(10, 1, '2024-03-08T14:00:00Z', 1300, 10.1255, 3.459, 3502, false, false, '91', 'Example Station', 'Note', 'roadtrip:fuel:x:2', NULL),
			(11, 1, '2024-03-01T14:00:00Z', 1000, 5, NULL, NULL, true, true, '', '', '', NULL, NULL),
			(12, 1, '2024-03-09T14:00:00Z', 1400, 5, NULL, NULL, false, false, '', '', '', NULL, now()),
			(16, 1, '2024-03-11T14:00:00Z', 1600, 4, NULL, NULL, false, false, '', '', '', NULL, NULL),
			(13, 1, '2024-03-10T15:00:00Z', 1500, 1, NULL, NULL, true, false, '', '', '', NULL, NULL),
			(15, 1, '2024-03-11T14:00:00Z', 1600, 3, NULL, NULL, true, false, '', '', '', NULL, NULL),
			(14, 1, '2024-03-10T14:00:00Z', 1500, 2, NULL, NULL, true, false, '', '', '', NULL, NULL),
			(20, 3, '2024-02-01T14:00:00Z', 500, 7, NULL, NULL, false, false, '', '', '', NULL, NULL),
			(21, 3, '2024-02-08T14:00:00Z', 800, 7, NULL, NULL, false, false, '', '', '', NULL, now())`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := store.New(pool)

	vehicles, err := s.Vehicles(ctx)
	if err != nil {
		t.Fatalf("Vehicles() error = %v", err)
	}
	for i := range vehicles {
		vehicles[i] = withoutTimes(t, vehicles[i])
	}
	year := 1999
	wantVehicles := []vehicle.Vehicle{
		{ID: 2, Fields: vehicle.Fields{Name: "A Hauler", DistanceUnit: "km", VolumeUnit: "l", Details: json.RawMessage("{}")}},
		{ID: 1, Fields: vehicle.Fields{Name: "b roadster", ModelYear: &year, Make: "Example", Model: "Roadster",
			DistanceUnit: "mi", VolumeUnit: "us_gal", Details: json.RawMessage("{}")}},
	}
	if !reflect.DeepEqual(vehicles, wantVehicles) {
		t.Fatalf("Vehicles() = %+v, want %+v", vehicles, wantVehicles)
	}

	if got, err := s.Vehicle(ctx, 1); err != nil || !reflect.DeepEqual(withoutTimes(t, got), wantVehicles[1]) {
		t.Fatalf("Vehicle(1) = %+v, %v", got, err)
	}
	for _, id := range []int64{3, 99} {
		if _, err := s.Vehicle(ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Vehicle(%d) error = %v, want ErrNotFound", id, err)
		}
	}

	at := func(day, hour int) time.Time { return time.Date(2024, 3, day, hour, 0, 0, 0, time.UTC) }
	price, cost := int64(34590), int64(3502)
	tests := []struct {
		name      string
		vehicleID int64
		want      []store.Fill
	}{
		{
			name:      "ordered by odometer, then time, then ID",
			vehicleID: 1,
			want: []store.Fill{
				{ID: 11, Odometer: 1000, FilledAt: at(1, 14), Volume: 50000, Partial: true, FollowsMissedFill: true},
				{ID: 10, Odometer: 1300, FilledAt: at(8, 14), Volume: 101255, UnitPrice: &price,
					CostCents: &cost, FuelGrade: "91", Station: "Example Station", Notes: "Note", ImportSource: "roadtrip:fuel:x:2"},
				{ID: 14, Odometer: 1500, FilledAt: at(10, 14), Volume: 20000, Partial: true},
				{ID: 13, Odometer: 1500, FilledAt: at(10, 15), Volume: 10000, Partial: true},
				{ID: 15, Odometer: 1600, FilledAt: at(11, 14), Volume: 30000, Partial: true},
				{ID: 16, Odometer: 1600, FilledAt: at(11, 14), Volume: 40000},
			},
		},
		{name: "vehicle with no fills", vehicleID: 2, want: []store.Fill{}},
		{
			name:      "deleted vehicle keeps its surviving fills",
			vehicleID: 3,
			want:      []store.Fill{{ID: 20, Odometer: 500, FilledAt: time.Date(2024, 2, 1, 14, 0, 0, 0, time.UTC), Volume: 70000}},
		},
		{name: "unknown vehicle", vehicleID: 99, want: []store.Fill{}},
	}
	for _, test := range tests {
		fills, err := s.Fills(ctx, test.vehicleID)
		if err != nil {
			t.Fatalf("%s: Fills(%d) error = %v", test.name, test.vehicleID, err)
		}
		if fills == nil || len(fills) != len(test.want) {
			t.Fatalf("%s: Fills(%d) = %+v, want %d fills", test.name, test.vehicleID, fills, len(test.want))
		}
		for i := range fills {
			// FilledAt's location carries no meaning, so compare instants.
			if !fills[i].FilledAt.Equal(test.want[i].FilledAt) {
				t.Fatalf("%s: fill %d FilledAt = %v, want %v", test.name, i, fills[i].FilledAt, test.want[i].FilledAt)
			}
			got, want := fills[i], test.want[i]
			got.FilledAt, want.FilledAt = time.Time{}, time.Time{}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: fill %d = %+v, want %+v", test.name, i, got, want)
			}
		}
	}
}

// TestFillScales checks that Fills scales volumes by fuel.VolumeScale and that
// the column keeps the same number of decimal places, so that the two cannot
// diverge without a failure.
func TestFillScales(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	var vehicleID int64
	var volumeText, priceText string
	if err := pool.QueryRow(ctx, `
		WITH vehicle AS (
			INSERT INTO vehicles (name, distance_unit, volume_unit) VALUES ('Example', 'mi', 'us_gal') RETURNING id
		)
		INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, unit_price)
		SELECT id, now(), 1, 12345.6789, 123.4567 FROM vehicle
		RETURNING vehicle_id, volume::text, unit_price::text`).Scan(&vehicleID, &volumeText, &priceText); err != nil {
		t.Fatalf("seed: %v", err)
	}
	fills, err := store.New(pool).Fills(ctx, vehicleID)
	if err != nil || len(fills) != 1 || fills[0].UnitPrice == nil {
		t.Fatalf("Fills() = %+v, %v", fills, err)
	}
	if got := decimal.FormatScaled(fills[0].Volume, fuel.VolumeScale); got != volumeText {
		t.Errorf("Volume %d at fuel.VolumeScale is %s, want the column's %s", fills[0].Volume, got, volumeText)
	}
	// Fill.UnitPrice documents four decimal places.
	if got := decimal.FormatScaled(*fills[0].UnitPrice, 4); got != priceText {
		t.Errorf("UnitPrice %d at scale 4 is %s, want the column's %s", *fills[0].UnitPrice, got, priceText)
	}
}

// TestPing checks that Ping succeeds against a live database and reports a
// context that is already done.
func TestPing(t *testing.T) {
	t.Parallel()
	s := store.New(dbtest.NewPool(t))
	if err := s.Ping(t.Context()); err != nil {
		t.Fatalf("Ping() = %v, want nil", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Ping(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ping() with a canceled context = %v, want an error matching context.Canceled", err)
	}
}

// withoutTimes checks that v has the timestamps the database set, then clears
// them so that the rest of v compares with a literal.
func withoutTimes(t *testing.T, v vehicle.Vehicle) vehicle.Vehicle {
	t.Helper()
	if v.CreatedAt.IsZero() || v.UpdatedAt.IsZero() {
		t.Fatalf("vehicle %d has no timestamps: %+v", v.ID, v)
	}
	v.CreatedAt, v.UpdatedAt = time.Time{}, time.Time{}
	return v
}
