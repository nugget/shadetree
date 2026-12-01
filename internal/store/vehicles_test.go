package store_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

// day is a date written into a fixture.
func day(text string) *civil.Date { return ptr(civil.MustParse(text)) }

// exampleVehicle is a synthetic vehicle with every field set, written with
// the surrounding space and lower case that a write normalizes.
func exampleVehicle() vehicle.Fields {
	return vehicle.Fields{Name: " Example Coupe ", ModelYear: ptr(2006), Make: "Example", Model: "Coupe",
		VIN: " examplevin0000001 ", Plate: "exm 123", DistanceUnit: vehicle.Miles, VolumeUnit: vehicle.USGallons,
		InServiceOn: day("2005-09-01"), AcquiredOn: day("2022-11-14"), AcquiredOdometer: ptr(int64(61234)),
		Details: json.RawMessage(`{"paint": "red"}`), Notes: "Bought from\nan example."}
}

// recordJSON is v as the API sends it, which is also what its change events
// must hold.
func recordJSON(t *testing.T, v any) []byte {
	t.Helper()
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	return out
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
	// The example sets every field, so a value bound to the wrong column
	// shows.
	if created.ID == 0 || !sameVehicleFields(t, created.Fields, in) || created.ImportSource != nil ||
		created.CreatedAt.IsZero() {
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
	// The event holds the vehicle exactly as the API sends it.
	if got := events(t, pool, "vehicles", created.ID); len(got) != 1 || got[0].Action != "vehicle_created" ||
		got[0].UserID == nil || *got[0].UserID != user || got[0].Data["before"] != nil ||
		!sameJSON(t, got[0].Data["after"], recordJSON(t, created)) {
		t.Errorf("events after create = %+v", got)
	}

	// Vehicles lists it among the seeded ones, by name.
	all, err := s.Vehicles(ctx)
	if err != nil || len(all) != 3 || all[0].ID != created.ID || all[0].VIN != created.VIN {
		t.Fatalf("Vehicles() = %+v, %v; want the new vehicle first of 3", all, err)
	}
	if got, err := s.Vehicle(ctx, created.ID); err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, created)) {
		t.Fatalf("Vehicle() = %+v, %v; want what CreateVehicle returned", got, err)
	}

	// A second vehicle can't take the VIN.
	twin := exampleVehicle()
	twin.Name = "Twin"
	var invalid *check.Error
	if _, err := s.CreateVehicle(ctx, user, twin); !errors.As(err, &invalid) || invalid.Field != "vin" {
		t.Fatalf("CreateVehicle() with a VIN in use: error = %v, want a check.Error for vin", err)
	}

	// Replacing changes every field but the VIN, so a value bound to the
	// wrong column shows, and it retires the vehicle.
	changed := vehicle.Fields{Name: "Example Wagon", ModelYear: ptr(2008), Make: "Exemplar", Model: "Wagon",
		VIN: "EXAMPLEVIN0000001", Plate: "EXM 456", DistanceUnit: vehicle.Kilometers, VolumeUnit: vehicle.Liters,
		InServiceOn: day("2007-10-01"), AcquiredOn: day("2023-01-02"), AcquiredOdometer: ptr(int64(70000)),
		RetiredOn: day("2026-05-01"), Details: json.RawMessage(`{"paint": "blue"}`), Notes: "Repainted."}
	replaced, err := s.ReplaceVehicle(ctx, 0, created.ID, changed)
	if err != nil {
		t.Fatalf("ReplaceVehicle() error = %v", err)
	}
	if replaced.ID != created.ID || !sameVehicleFields(t, replaced.Fields, changed) ||
		!replaced.CreatedAt.Equal(created.CreatedAt) || !replaced.UpdatedAt.After(created.UpdatedAt) {
		t.Fatalf("ReplaceVehicle() = %+v", replaced)
	}
	// Replacing it again with only what a vehicle needs clears the rest.
	cleared := vehicle.Fields{Name: "Example Wagon", VIN: "EXAMPLEVIN0000001", DistanceUnit: vehicle.Miles,
		VolumeUnit: vehicle.USGallons}
	emptied, err := s.ReplaceVehicle(ctx, 0, created.ID, cleared)
	if err != nil {
		t.Fatalf("ReplaceVehicle(cleared) error = %v", err)
	}
	if !sameVehicleFields(t, emptied.Fields, cleared) {
		t.Fatalf("ReplaceVehicle(cleared) = %+v", emptied)
	}
	got := events(t, pool, "vehicles", created.ID)
	if len(got) != 3 || got[1].Action != "vehicle_updated" || got[1].UserID != nil ||
		!sameJSON(t, got[1].Data["before"], recordJSON(t, created)) ||
		!sameJSON(t, got[1].Data["after"], recordJSON(t, replaced)) ||
		!sameJSON(t, got[2].Data["before"], recordJSON(t, replaced)) ||
		!sameJSON(t, got[2].Data["after"], recordJSON(t, emptied)) {
		t.Errorf("events after the replaces = %+v", got)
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
	if _, err := s.ReplaceVehicle(ctx, user, created.ID, cleared); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ReplaceVehicle() after delete: error = %v, want ErrNotFound", err)
	}
	if got := events(t, pool, "vehicles", created.ID); len(got) != 4 || got[3].Action != "vehicle_deleted" ||
		got[3].Data["after"] != nil || !sameJSON(t, got[3].Data["before"], recordJSON(t, emptied)) {
		t.Errorf("events after delete = %+v", got)
	}
	if _, err := s.CreateVehicle(ctx, user, twin); err != nil {
		t.Errorf("CreateVehicle() with a deleted vehicle's VIN: error = %v", err)
	}
}

// sameVehicleFields reports whether got is want as the store saves it: want
// normalized, with details compared as JSON values, since PostgreSQL
// rewrites their spacing.
func sameVehicleFields(t *testing.T, got, want vehicle.Fields) bool {
	t.Helper()
	if err := want.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if !sameJSON(t, got.Details, want.Details) {
		return false
	}
	got.Details, want.Details = nil, nil
	return reflect.DeepEqual(got, want)
}

// TestVehicleTypedRoundTrip writes the edges of each typed column and reads
// them back unchanged: NULL and the extreme dates, an import source, and
// timestamps in UTC.
func TestVehicleTypedRoundTrip(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	s := store.New(pool)
	ctx := t.Context()
	f := vehicle.Fields{Name: "Edges", DistanceUnit: vehicle.Kilometers, VolumeUnit: vehicle.Liters,
		InServiceOn: day("1900-01-01"), AcquiredOn: day("9999-12-31")}
	created, err := s.CreateVehicle(ctx, 0, f)
	if err != nil {
		t.Fatalf("CreateVehicle() error = %v", err)
	}
	if *created.InServiceOn != civil.MustParse("1900-01-01") || *created.AcquiredOn != civil.MustParse("9999-12-31") ||
		created.RetiredOn != nil || created.ModelYear != nil || created.AcquiredOdometer != nil {
		t.Errorf("CreateVehicle() = %+v", created)
	}
	if created.CreatedAt.Location() != time.UTC || created.UpdatedAt.Location() != time.UTC {
		t.Errorf("timestamps in %v and %v, want UTC", created.CreatedAt.Location(), created.UpdatedAt.Location())
	}
	var imported int64
	if err := pool.QueryRow(ctx, `INSERT INTO vehicles (name, distance_unit, volume_unit, import_source)
		VALUES ('Imported', 'mi', 'us_gal', 'lubelogger:vehicles:1') RETURNING id`).Scan(&imported); err != nil {
		t.Fatalf("seed imported vehicle: %v", err)
	}
	if v, err := s.Vehicle(ctx, imported); err != nil || v.ImportSource == nil || *v.ImportSource != "lubelogger:vehicles:1" {
		t.Errorf("Vehicle(imported) = %+v, %v; want its import source", v, err)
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
	valid := vehicle.Fields{Name: "Renamed", DistanceUnit: vehicle.Miles, VolumeUnit: vehicle.USGallons}
	// Its VIN is taken whatever the case, for a new vehicle and a replaced one.
	takesVIN := valid
	takesVIN.VIN = "IMPORTEDVIN000001"
	var invalid *check.Error
	if _, err := s.CreateVehicle(ctx, 0, takesVIN); !errors.As(err, &invalid) || invalid.Field != "vin" {
		t.Errorf("CreateVehicle() with an imported VIN: error = %v, want a check.Error for vin", err)
	}
	if _, err := s.ReplaceVehicle(ctx, 0, 1, takesVIN); !errors.As(err, &invalid) || invalid.Field != "vin" {
		t.Errorf("ReplaceVehicle() with an imported VIN: error = %v, want a check.Error for vin", err)
	}
	if _, err := s.ReplaceVehicle(ctx, 0, imported, valid); !errors.Is(err, store.ErrReadOnly) {
		t.Errorf("ReplaceVehicle(imported) error = %v, want ErrReadOnly", err)
	}
	if err := s.DeleteVehicle(ctx, 0, imported); !errors.Is(err, store.ErrReadOnly) {
		t.Errorf("DeleteVehicle(imported) error = %v, want ErrReadOnly", err)
	}
	if v, err := s.Vehicle(ctx, imported); err != nil || v.Name != "Imported Wagon" || v.ImportSource == nil ||
		*v.ImportSource != "lubelogger:vehicles:9" {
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
			var invalid *check.Error
			switch {
			case err == nil:
				kept++
			case !errors.As(err, &invalid) || invalid.Field != "vin":
				t.Errorf("write %d: error = %v, want none or a check.Error for vin", i, err)
			}
		}
		if kept != 1 {
			t.Fatalf("%d of %d concurrent writes kept the VIN, want 1", kept, writers)
		}
	}
	racer := func(i int, vin string) vehicle.Fields {
		return vehicle.Fields{Name: fmt.Sprintf("Racer %d", i), VIN: vin, DistanceUnit: vehicle.Miles,
			VolumeUnit: vehicle.USGallons}
	}
	race(func(i int) error {
		_, err := s.CreateVehicle(t.Context(), 0, racer(i, "RACEVIN0000000001"))
		return err
	})
	ids := make([]int64, writers)
	for i := range writers {
		v, err := s.CreateVehicle(t.Context(), 0, racer(i+writers, ""))
		if err != nil {
			t.Fatalf("CreateVehicle() error = %v", err)
		}
		ids[i] = v.ID
	}
	race(func(i int) error {
		_, err := s.ReplaceVehicle(t.Context(), 0, ids[i], racer(i+writers, "RACEVIN0000000002"))
		return err
	})
}

// TestVehicleValidation checks that a write runs vehicle.Fields.Normalize and
// the rules only the database can check, and that a refusal writes nothing.
// The package vehicle tests the rules themselves.
func TestVehicleValidation(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	s := store.New(pool)
	tests := []struct {
		name    string
		details string
		field   string // empty when the input is valid
	}{
		{name: "valid", details: `{}`},
		{name: "a rule Normalize checks", details: `[]`, field: "details"},
		{name: "details PostgreSQL refuses", details: `{"paint": "a\u0000b"}`, field: "details"},
		// Go allows any digits without an exponent; numeric keeps at most
		// 16383 after the point.
		{name: "a number beyond numeric", details: `{"total": 0.` + strings.Repeat("0", 16383) + `1}`, field: "details"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := vehicle.Fields{Name: tt.name, DistanceUnit: vehicle.Miles, VolumeUnit: vehicle.USGallons,
				Details: json.RawMessage(tt.details)}
			_, err := s.CreateVehicle(t.Context(), 0, f)
			var invalid *check.Error
			switch {
			case tt.field == "" && err != nil:
				t.Fatalf("CreateVehicle() error = %v, want none", err)
			case tt.field != "" && (!errors.As(err, &invalid) || invalid.Field != tt.field):
				t.Fatalf("CreateVehicle() error = %v, want a check.Error for %s", err, tt.field)
			case tt.field != "" && strings.Contains(invalid.Error(), "paint"):
				t.Fatalf("check.Error %q repeats the input", invalid.Error())
			}
			var count int
			if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM vehicles WHERE name = $1`, tt.name).Scan(&count); err != nil {
				t.Fatalf("count vehicles: %v", err)
			}
			if want := map[bool]int{true: 1, false: 0}[tt.field == ""]; count != want {
				t.Fatalf("%d vehicles named %q, want %d", count, tt.name, want)
			}
		})
	}
}
