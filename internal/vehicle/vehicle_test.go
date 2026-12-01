package vehicle_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/vehicle"
)

func ptr[T any](v T) *T { return &v }

func TestNormalize(t *testing.T) {
	t.Parallel()
	base := func() vehicle.Fields {
		return vehicle.Fields{Name: "Example", DistanceUnit: vehicle.Miles, VolumeUnit: vehicle.USGallons}
	}
	day := func(text string) *civil.Date { return ptr(civil.MustParse(text)) }
	tests := []struct {
		name  string
		edit  func(*vehicle.Fields)
		field string // empty when the fields are valid
	}{
		{name: "valid with only what is required", edit: func(*vehicle.Fields) {}},
		{name: "metric units", edit: func(f *vehicle.Fields) { f.DistanceUnit, f.VolumeUnit = vehicle.Kilometers, vehicle.Liters }},
		{name: "a short VIN from before 1981", edit: func(f *vehicle.Fields) { f.VIN = "HAN5L12345" }},
		{name: "model years at the limits", edit: func(f *vehicle.Fields) { f.ModelYear = ptr(1900) }},
		{name: "a vehicle on order", edit: func(f *vehicle.Fields) { f.ModelYear = ptr(2100) }},
		{name: "retired the day it arrived", edit: func(f *vehicle.Fields) {
			f.AcquiredOn, f.RetiredOn = day("2024-01-01"), day("2024-01-01")
		}},
		{name: "details null", edit: func(f *vehicle.Fields) { f.Details = json.RawMessage(`null`) }},
		{name: "no name", edit: func(f *vehicle.Fields) { f.Name = "" }, field: "name"},
		{name: "a blank name", edit: func(f *vehicle.Fields) { f.Name = " \t " }, field: "name"},
		{name: "a control character", edit: func(f *vehicle.Fields) { f.Model = "bell\a" }, field: "model"},
		{name: "a long plate", edit: func(f *vehicle.Fields) { f.Plate = strings.Repeat("X", 501) }, field: "plate"},
		{name: "model year 1899", edit: func(f *vehicle.Fields) { f.ModelYear = ptr(1899) }, field: "model_year"},
		{name: "a mistyped model year", edit: func(f *vehicle.Fields) { f.ModelYear = ptr(20224) }, field: "model_year"},
		{name: "a VIN too long", edit: func(f *vehicle.Fields) { f.VIN = strings.Repeat("A", 18) }, field: "vin"},
		{name: "a VIN with a space", edit: func(f *vehicle.Fields) { f.VIN = "ABC 123" }, field: "vin"},
		{name: "a VIN with a dash", edit: func(f *vehicle.Fields) { f.VIN = "ABC-123" }, field: "vin"},
		{name: "no distance unit", edit: func(f *vehicle.Fields) { f.DistanceUnit = "" }, field: "distance_unit"},
		{name: "an unknown distance unit", edit: func(f *vehicle.Fields) { f.DistanceUnit = "miles" }, field: "distance_unit"},
		{name: "an unknown volume unit", edit: func(f *vehicle.Fields) { f.VolumeUnit = "gal" }, field: "volume_unit"},
		{name: "the zero Date", edit: func(f *vehicle.Fields) { f.InServiceOn = &civil.Date{} }, field: "in_service_on"},
		{name: "a date before 1900", edit: func(f *vehicle.Fields) { f.AcquiredOn = day("1899-12-31") }, field: "acquired_on"},
		{name: "retired before it arrived", edit: func(f *vehicle.Fields) {
			f.AcquiredOn, f.RetiredOn = day("2024-01-02"), day("2024-01-01")
		}, field: "retired_on"},
		{name: "a negative odometer", edit: func(f *vehicle.Fields) { f.AcquiredOdometer = ptr(int64(-1)) }, field: "acquired_odometer"},
		{name: "an odometer too large", edit: func(f *vehicle.Fields) { f.AcquiredOdometer = ptr(int64(1) << 31) }, field: "acquired_odometer"},
		{name: "NUL in notes", edit: func(f *vehicle.Fields) { f.Notes = "a\x00b" }, field: "notes"},
		{name: "details not an object", edit: func(f *vehicle.Fields) { f.Details = json.RawMessage(`[]`) }, field: "details"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := base()
			tt.edit(&f)
			err := f.Normalize()
			var invalid *check.Error
			switch {
			case tt.field == "" && err != nil:
				t.Fatalf("Normalize() error = %v, want none", err)
			case tt.field != "" && (!errors.As(err, &invalid) || invalid.Field != tt.field):
				t.Fatalf("Normalize() error = %v, want a check.Error for %s", err, tt.field)
			case tt.field != "" && strings.Contains(invalid.Error(), "\a"):
				t.Fatalf("check.Error %q repeats the input", invalid.Error())
			}
		})
	}
}

// TestNormalizeCanonicalForm checks what Normalize changes, not just what it
// refuses.
func TestNormalizeCanonicalForm(t *testing.T) {
	t.Parallel()
	f := vehicle.Fields{Name: " Example Coupe ", VIN: " examplevin0000001 ", Plate: "exm 123",
		DistanceUnit: vehicle.Miles, VolumeUnit: vehicle.USGallons}
	if err := f.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if f.Name != "Example Coupe" || f.VIN != "EXAMPLEVIN0000001" || f.Plate != "EXM 123" || string(f.Details) != "{}" {
		t.Fatalf("Normalize() left %+v", f)
	}
}

func TestUnits(t *testing.T) {
	t.Parallel()
	for _, u := range vehicle.DistanceUnits() {
		if !u.Valid() {
			t.Errorf("%q is listed but not Valid", u)
		}
	}
	for _, u := range vehicle.VolumeUnits() {
		if !u.Valid() {
			t.Errorf("%q is listed but not Valid", u)
		}
	}
	if vehicle.DistanceUnit("MI").Valid() || vehicle.VolumeUnit("").Valid() {
		t.Error("an unlisted unit is Valid")
	}
	// The lists are the caller's to change.
	vehicle.DistanceUnits()[0] = "furlongs"
	if !vehicle.Miles.Valid() {
		t.Error("changing a returned list changed the units")
	}
}

// ExampleVehicle shows a stored vehicle's JSON, which is what the API sends
// and what change events record.
func ExampleVehicle() {
	v := vehicle.Vehicle{
		ID: 3,
		Fields: vehicle.Fields{Name: "Example Coupe", ModelYear: ptr(2006), Make: "Example", Model: "Coupe",
			VIN: "EXAMPLEVIN0000001", DistanceUnit: vehicle.Miles, VolumeUnit: vehicle.USGallons,
			AcquiredOn: ptr(civil.MustParse("2022-11-14")), AcquiredOdometer: ptr(int64(61234)),
			Details: json.RawMessage(`{"paint":"red"}`)},
		CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		UpdatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	out, err := json.Marshal(v)
	fmt.Println(string(out), err)
	// Output:
	// {"id":3,"name":"Example Coupe","model_year":2006,"make":"Example","model":"Coupe","vin":"EXAMPLEVIN0000001","plate":"","distance_unit":"mi","volume_unit":"us_gal","in_service_on":null,"acquired_on":"2022-11-14","acquired_odometer":61234,"retired_on":null,"details":{"paint":"red"},"notes":"","import_source":null,"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05Z"} <nil>
}
