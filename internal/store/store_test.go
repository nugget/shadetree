package store_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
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
		INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, unit_price, cost_cents, partial,
			follows_missed_fill, fuel_grade, station, notes, import_source, deleted_at) VALUES
			(1, '2024-03-08T14:00:00Z', 1300, 10.1255, 3.459, 3502, false, false, '91', 'Example Station', 'Note', 'roadtrip:fuel:x:2', NULL),
			(1, '2024-03-01T14:00:00Z', 1000, 5, NULL, NULL, true, true, '', '', '', NULL, NULL),
			(1, '2024-03-09T14:00:00Z', 1400, 5, NULL, NULL, false, false, '', '', '', NULL, now())`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := store.New(pool)

	vehicles, err := s.Vehicles(ctx)
	if err != nil {
		t.Fatalf("Vehicles() error = %v", err)
	}
	year := 1999
	wantVehicles := []store.Vehicle{
		{ID: 2, Name: "A Hauler", DistanceUnit: "km", VolumeUnit: "l"},
		{ID: 1, Name: "b roadster", ModelYear: &year, Make: "Example", Model: "Roadster", DistanceUnit: "mi", VolumeUnit: "us_gal"},
	}
	if !reflect.DeepEqual(vehicles, wantVehicles) {
		t.Fatalf("Vehicles() = %+v, want %+v", vehicles, wantVehicles)
	}

	if got, err := s.Vehicle(ctx, 1); err != nil || !reflect.DeepEqual(got, wantVehicles[1]) {
		t.Fatalf("Vehicle(1) = %+v, %v", got, err)
	}
	for _, id := range []int64{3, 99} {
		if _, err := s.Vehicle(ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Vehicle(%d) error = %v, want ErrNotFound", id, err)
		}
	}

	fills, err := s.Fills(ctx, 1)
	if err != nil {
		t.Fatalf("Fills() error = %v", err)
	}
	price, cost := int64(34590), int64(3502)
	want := []store.Fill{
		{Odometer: 1000, FilledAt: time.Date(2024, 3, 1, 14, 0, 0, 0, time.UTC), Volume: 50000, Partial: true, FollowsMissedFill: true},
		{Odometer: 1300, FilledAt: time.Date(2024, 3, 8, 14, 0, 0, 0, time.UTC), Volume: 101255, UnitPrice: &price,
			CostCents: &cost, FuelGrade: "91", Station: "Example Station", Notes: "Note", ImportSource: "roadtrip:fuel:x:2"},
	}
	if len(fills) != len(want) {
		t.Fatalf("Fills() returned %d fills, want %d", len(fills), len(want))
	}
	for i := range fills {
		if fills[i].ID == 0 || !fills[i].FilledAt.Equal(want[i].FilledAt) {
			t.Fatalf("fill %d = %+v", i, fills[i])
		}
		fills[i].ID, fills[i].FilledAt, want[i].FilledAt = 0, time.Time{}, time.Time{}
		if !reflect.DeepEqual(fills[i], want[i]) {
			t.Fatalf("fill %d = %+v, want %+v", i, fills[i], want[i])
		}
	}
}
