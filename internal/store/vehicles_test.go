package store_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

// exampleVehicle is a synthetic vehicle with every field set, written with
// the surrounding space and lower case that a write normalizes.
func exampleVehicle() store.VehicleInput {
	return store.VehicleInput{Name: " Example Coupe ", ModelYear: ptr(2006), Make: "Example", Model: "Coupe",
		VIN: " examplevin0000001 ", Plate: "exm 123", DistanceUnit: "mi", VolumeUnit: "us_gal", InServiceOn: "2005-09-01",
		AcquiredOn: "2022-11-14", AcquiredOdometer: ptr(int64(61234)), Details: json.RawMessage(`{"paint": "red"}`),
		Notes: "Bought from\nan example."}
}

func TestVehicleLifecycle(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	user := seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	ctx := t.Context()

	in := exampleVehicle()
	created, err := s.CreateVehicle(ctx, user, in)
	if err != nil {
		t.Fatalf("CreateVehicle() error = %v", err)
	}
	if created.Name != "Example Coupe" || created.VIN != "EXAMPLEVIN0000001" || created.Plate != "EXM 123" ||
		created.ModelYear == nil || *created.ModelYear != 2006 || created.InServiceOn != "2005-09-01" ||
		created.AcquiredOn != "2022-11-14" || created.AcquiredOdometer == nil || *created.AcquiredOdometer != 61234 ||
		created.RetiredOn != "" || created.Notes != in.Notes || created.ImportSource != "" ||
		!sameJSON(t, created.Details, in.Details) || created.CreatedAt.IsZero() {
		t.Fatalf("CreateVehicle() = %+v", created)
	}
	if in.VIN != " examplevin0000001 " {
		t.Errorf("CreateVehicle() changed the caller's input to %q", in.VIN)
	}
	var createdBy *int64
	if err := pool.QueryRow(ctx, `SELECT created_by FROM vehicles WHERE id = $1`, created.ID).Scan(&createdBy); err != nil ||
		createdBy == nil || *createdBy != user {
		t.Errorf("created_by = %v, %v; want %d", createdBy, err, user)
	}
	if got := events(t, pool, "vehicles", created.ID); len(got) != 1 || got[0].Action != "vehicle_created" ||
		got[0].UserID == nil || *got[0].UserID != user || got[0].Data["before"] != nil ||
		!strings.Contains(string(got[0].Data["after"]), `"vin": "EXAMPLEVIN0000001"`) {
		t.Errorf("events after create = %+v", got)
	}

	// Vehicles lists it among the seeded ones, by name.
	all, err := s.Vehicles(ctx)
	if err != nil || len(all) != 3 || all[0].ID != created.ID || all[0].VIN != created.VIN {
		t.Fatalf("Vehicles() = %+v, %v; want the new vehicle first of 3", all, err)
	}
	if got, err := s.Vehicle(ctx, created.ID); err != nil || got.Plate != "EXM 123" || got.AcquiredOn != "2022-11-14" {
		t.Fatalf("Vehicle() = %+v, %v", got, err)
	}

	// A second vehicle can't take the VIN.
	twin := exampleVehicle()
	twin.Name = "Twin"
	var invalid *store.ValidationError
	if _, err := s.CreateVehicle(ctx, user, twin); !errors.As(err, &invalid) || invalid.Field != "vin" {
		t.Fatalf("CreateVehicle() with a VIN in use: error = %v, want a ValidationError for vin", err)
	}

	// Replacing keeps the VIN, clears what is left out, and retires it.
	replacement := store.VehicleInput{Name: "Example Coupe", VIN: "EXAMPLEVIN0000001", DistanceUnit: "km",
		VolumeUnit: "l", AcquiredOn: "2022-11-14", RetiredOn: "2026-05-01"}
	replaced, err := s.ReplaceVehicle(ctx, 0, created.ID, replacement)
	if err != nil {
		t.Fatalf("ReplaceVehicle() error = %v", err)
	}
	if replaced.ModelYear != nil || replaced.Plate != "" || replaced.DistanceUnit != "km" || replaced.RetiredOn != "2026-05-01" ||
		replaced.AcquiredOdometer != nil || string(replaced.Details) != "{}" || replaced.Notes != "" ||
		!replaced.UpdatedAt.After(created.UpdatedAt) {
		t.Fatalf("ReplaceVehicle() = %+v", replaced)
	}
	got := events(t, pool, "vehicles", created.ID)
	if len(got) != 2 || got[1].Action != "vehicle_updated" || got[1].UserID != nil ||
		!strings.Contains(string(got[1].Data["before"]), `"plate": "EXM 123"`) ||
		!strings.Contains(string(got[1].Data["after"]), `"retired_on": "2026-05-01"`) {
		t.Errorf("events after replace = %+v", got)
	}

	// Deleting hides it and frees its VIN.
	if err := s.DeleteVehicle(ctx, user, created.ID); err != nil {
		t.Fatalf("DeleteVehicle() error = %v", err)
	}
	if _, err := s.Vehicle(ctx, created.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Vehicle() after delete: error = %v, want ErrNotFound", err)
	}
	if err := s.DeleteVehicle(ctx, user, created.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("DeleteVehicle() again: error = %v, want ErrNotFound", err)
	}
	if _, err := s.ReplaceVehicle(ctx, user, created.ID, replacement); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ReplaceVehicle() after delete: error = %v, want ErrNotFound", err)
	}
	if got := events(t, pool, "vehicles", created.ID); len(got) != 3 || got[2].Action != "vehicle_deleted" ||
		got[2].Data["after"] != nil || got[2].Data["before"] == nil {
		t.Errorf("events after delete = %+v", got)
	}
	if _, err := s.CreateVehicle(ctx, user, twin); err != nil {
		t.Errorf("CreateVehicle() with a deleted vehicle's VIN: error = %v", err)
	}
}

func TestVehicleRefusals(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	ctx := t.Context()
	var imported int64
	// The LubeLogger importer keeps a VIN's case, so this one is lower case.
	if err := pool.QueryRow(ctx, `INSERT INTO vehicles (name, vin, distance_unit, volume_unit, import_source)
		VALUES ('Imported Wagon', 'importedvin000001', 'mi', 'us_gal', 'lubelogger:vehicles:9') RETURNING id`).Scan(&imported); err != nil {
		t.Fatalf("seed imported vehicle: %v", err)
	}
	valid := store.VehicleInput{Name: "Renamed", DistanceUnit: "mi", VolumeUnit: "us_gal"}
	// Its VIN is taken whatever the case, for a new vehicle and a replaced one.
	takesVIN := valid
	takesVIN.VIN = "IMPORTEDVIN000001"
	var invalid *store.ValidationError
	if _, err := s.CreateVehicle(ctx, 0, takesVIN); !errors.As(err, &invalid) || invalid.Field != "vin" {
		t.Errorf("CreateVehicle() with an imported VIN: error = %v, want a ValidationError for vin", err)
	}
	if _, err := s.ReplaceVehicle(ctx, 0, 1, takesVIN); !errors.As(err, &invalid) || invalid.Field != "vin" {
		t.Errorf("ReplaceVehicle() with an imported VIN: error = %v, want a ValidationError for vin", err)
	}
	if _, err := s.ReplaceVehicle(ctx, 0, imported, valid); !errors.Is(err, store.ErrReadOnly) {
		t.Errorf("ReplaceVehicle(imported) error = %v, want ErrReadOnly", err)
	}
	if err := s.DeleteVehicle(ctx, 0, imported); !errors.Is(err, store.ErrReadOnly) {
		t.Errorf("DeleteVehicle(imported) error = %v, want ErrReadOnly", err)
	}
	if v, err := s.Vehicle(ctx, imported); err != nil || v.Name != "Imported Wagon" || v.ImportSource != "lubelogger:vehicles:9" {
		t.Errorf("Vehicle(imported) = %+v, %v; want it unchanged", v, err)
	}
	// Vehicle 3 is deleted, and 99 doesn't exist.
	for _, id := range []int64{3, 99} {
		if _, err := s.ReplaceVehicle(ctx, 0, id, valid); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("ReplaceVehicle(%d) error = %v, want ErrNotFound", id, err)
		}
		if err := s.DeleteVehicle(ctx, 0, id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("DeleteVehicle(%d) error = %v, want ErrNotFound", id, err)
		}
	}
	// A refused replace changes nothing.
	bad := valid
	bad.DistanceUnit = "miles"
	if _, err := s.ReplaceVehicle(ctx, 0, 1, bad); err == nil {
		t.Fatal("ReplaceVehicle() with a bad unit succeeded")
	}
	if v, err := s.Vehicle(ctx, 1); err != nil || v.Name != "Example Roadster" {
		t.Errorf("Vehicle(1) = %+v, %v; want it unchanged", v, err)
	}
	if got := events(t, pool, "vehicles", 1); len(got) != 0 {
		t.Errorf("events after refusals = %+v, want none", got)
	}
}

// TestVehicleVINRace writes one VIN from several goroutines at once, first by
// creating vehicles and then by replacing them, and checks that each time
// exactly one write keeps it.
func TestVehicleVINRace(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	s := store.New(pool)
	const writers = 8
	race := func(write func(i int) error) {
		t.Helper()
		errs := make([]error, writers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range writers {
			wg.Go(func() {
				<-start
				errs[i] = write(i)
			})
		}
		close(start)
		wg.Wait()
		kept := 0
		for i, err := range errs {
			var invalid *store.ValidationError
			switch {
			case err == nil:
				kept++
			case !errors.As(err, &invalid) || invalid.Field != "vin":
				t.Errorf("write %d: error = %v, want none or a ValidationError for vin", i, err)
			}
		}
		if kept != 1 {
			t.Fatalf("%d of %d concurrent writes kept the VIN, want 1", kept, writers)
		}
	}
	vehicle := func(i int, vin string) store.VehicleInput {
		return store.VehicleInput{Name: fmt.Sprintf("Racer %d", i), VIN: vin, DistanceUnit: "mi", VolumeUnit: "us_gal"}
	}
	race(func(i int) error {
		_, err := s.CreateVehicle(t.Context(), 0, vehicle(i, "RACEVIN0000000001"))
		return err
	})
	ids := make([]int64, writers)
	for i := range writers {
		v, err := s.CreateVehicle(t.Context(), 0, vehicle(i+writers, ""))
		if err != nil {
			t.Fatalf("CreateVehicle() error = %v", err)
		}
		ids[i] = v.ID
	}
	race(func(i int) error {
		_, err := s.ReplaceVehicle(t.Context(), 0, ids[i], vehicle(i+writers, "RACEVIN0000000002"))
		return err
	})
}

func TestVehicleValidation(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	base := func() store.VehicleInput {
		return store.VehicleInput{Name: "Example", DistanceUnit: "mi", VolumeUnit: "us_gal"}
	}
	tests := []struct {
		name  string
		edit  func(*store.VehicleInput)
		field string // empty when the input is valid
	}{
		{name: "valid with only what is required", edit: func(*store.VehicleInput) {}},
		{name: "metric units", edit: func(in *store.VehicleInput) { in.DistanceUnit, in.VolumeUnit = "km", "l" }},
		{name: "a short VIN from before 1981", edit: func(in *store.VehicleInput) { in.VIN = "HAN5L12345" }},
		{name: "model years at the limits", edit: func(in *store.VehicleInput) { in.ModelYear = ptr(1900) }},
		{name: "a vehicle on order", edit: func(in *store.VehicleInput) { in.ModelYear = ptr(2100) }},
		{name: "retired the day it arrived", edit: func(in *store.VehicleInput) {
			in.AcquiredOn, in.RetiredOn = "2024-01-01", "2024-01-01"
		}},
		{name: "no name", edit: func(in *store.VehicleInput) { in.Name = "" }, field: "name"},
		{name: "a blank name", edit: func(in *store.VehicleInput) { in.Name = " \t " }, field: "name"},
		{name: "a control character", edit: func(in *store.VehicleInput) { in.Model = "bell\a" }, field: "model"},
		{name: "a long plate", edit: func(in *store.VehicleInput) { in.Plate = strings.Repeat("X", 501) }, field: "plate"},
		{name: "model year 1899", edit: func(in *store.VehicleInput) { in.ModelYear = ptr(1899) }, field: "model_year"},
		{name: "a mistyped model year", edit: func(in *store.VehicleInput) { in.ModelYear = ptr(20224) }, field: "model_year"},
		{name: "a VIN too long", edit: func(in *store.VehicleInput) { in.VIN = strings.Repeat("A", 18) }, field: "vin"},
		{name: "a VIN with a space", edit: func(in *store.VehicleInput) { in.VIN = "ABC 123" }, field: "vin"},
		{name: "a VIN with a dash", edit: func(in *store.VehicleInput) { in.VIN = "ABC-123" }, field: "vin"},
		{name: "no distance unit", edit: func(in *store.VehicleInput) { in.DistanceUnit = "" }, field: "distance_unit"},
		{name: "an unknown distance unit", edit: func(in *store.VehicleInput) { in.DistanceUnit = "miles" }, field: "distance_unit"},
		{name: "an unknown volume unit", edit: func(in *store.VehicleInput) { in.VolumeUnit = "gal" }, field: "volume_unit"},
		{name: "an impossible date", edit: func(in *store.VehicleInput) { in.InServiceOn = "2024-02-30" }, field: "in_service_on"},
		{name: "a date before 1900", edit: func(in *store.VehicleInput) { in.AcquiredOn = "1899-12-31" }, field: "acquired_on"},
		{name: "retired before it arrived", edit: func(in *store.VehicleInput) {
			in.AcquiredOn, in.RetiredOn = "2024-01-02", "2024-01-01"
		}, field: "retired_on"},
		{name: "a negative odometer", edit: func(in *store.VehicleInput) { in.AcquiredOdometer = ptr(int64(-1)) }, field: "acquired_odometer"},
		{name: "an odometer too large", edit: func(in *store.VehicleInput) { in.AcquiredOdometer = ptr(int64(1) << 31) }, field: "acquired_odometer"},
		{name: "NUL in notes", edit: func(in *store.VehicleInput) { in.Notes = "a\x00b" }, field: "notes"},
		{name: "details not an object", edit: func(in *store.VehicleInput) { in.Details = json.RawMessage(`[]`) }, field: "details"},
		{name: "details jsonb refuses", edit: func(in *store.VehicleInput) {
			in.Details = json.RawMessage(`{"paint": "a\u0000b"}`)
		}, field: "details"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in := base()
			tt.edit(&in)
			_, err := s.CreateVehicle(t.Context(), 0, in)
			var invalid *store.ValidationError
			switch {
			case tt.field == "" && err != nil:
				t.Fatalf("CreateVehicle() error = %v, want none", err)
			case tt.field != "" && (!errors.As(err, &invalid) || invalid.Field != tt.field):
				t.Fatalf("CreateVehicle() error = %v, want a ValidationError for %s", err, tt.field)
			case tt.field != "" && strings.Contains(invalid.Error(), "\a"):
				t.Fatalf("ValidationError %q repeats the input", invalid.Error())
			}
		})
	}
}
