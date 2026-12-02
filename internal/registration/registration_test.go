package registration_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/registration"
)

func day(text string) *civil.Date { d := civil.MustParse(text); return &d }

func ptr[T any](v T) *T { return &v }

// renewal is a renewal paid ahead of its period, all synthetic.
func renewal() registration.Fields {
	return registration.Fields{VehicleID: 1, Jurisdiction: " us-tx ", Plate: " exm 123 ", Class: " passenger ",
		StartsOn: civil.MustParse("2026-02-01"), IssuedOn: day("2025-11-07"), ExpiresOn: day("2027-01-31"),
		CostCents: ptr(int64(7450)), Notes: "Renewed online"}
}

func TestNormalize(t *testing.T) {
	t.Parallel()
	f := renewal()
	if err := f.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if f.Jurisdiction != "US-TX" || f.Plate != "EXM 123" || f.Class != "passenger" || string(f.Details) != "{}" {
		t.Fatalf("Normalize() = %+v, want the jurisdiction and plate upper-cased, text trimmed, and details {}", f)
	}

	for _, code := range []string{"DE", "US-TX", "GB-ENG", "FR-75", "us-ca"} {
		f := renewal()
		f.Jurisdiction = code
		if err := f.Normalize(); err != nil {
			t.Errorf("Normalize() with jurisdiction %q error = %v", code, err)
		}
	}
	tests := []struct {
		name   string
		change func(*registration.Fields)
		field  string
	}{
		{"no vehicle", func(f *registration.Fields) { f.VehicleID = 0 }, "vehicle_id"},
		{"no jurisdiction", func(f *registration.Fields) { f.Jurisdiction = "" }, "jurisdiction"},
		{"a country name", func(f *registration.Fields) { f.Jurisdiction = "Texas" }, "jurisdiction"},
		{"a three-letter country", func(f *registration.Fields) { f.Jurisdiction = "USA-TX" }, "jurisdiction"},
		{"an empty subdivision", func(f *registration.Fields) { f.Jurisdiction = "US-" }, "jurisdiction"},
		{"a long subdivision", func(f *registration.Fields) { f.Jurisdiction = "US-TEXA" }, "jurisdiction"},
		{"a digit in the country", func(f *registration.Fields) { f.Jurisdiction = "U1-TX" }, "jurisdiction"},
		{"a control character in the plate", func(f *registration.Fields) { f.Plate = "EXM\n123" }, "plate"},
		{"no start", func(f *registration.Fields) { f.StartsOn = civil.Date{} }, "starts_on"},
		{"an ancient start", func(f *registration.Fields) { f.StartsOn = civil.MustParse("0202-02-01") }, "starts_on"},
		{"an expiry before the start", func(f *registration.Fields) { f.ExpiresOn = day("2026-01-31") }, "expires_on"},
		{"a negative cost", func(f *registration.Fields) { f.CostCents = ptr(int64(-1)) }, "cost_cents"},
		{"details that aren't an object", func(f *registration.Fields) { f.Details = json.RawMessage("[]") }, "details"},
	}
	for _, test := range tests {
		f := renewal()
		test.change(&f)
		var invalid *check.Error
		if err := f.Normalize(); !errors.As(err, &invalid) || invalid.Field != test.field {
			t.Errorf("Normalize() with %s error = %v, want a check.Error for %s", test.name, err, test.field)
		}
	}

	// A notice kept without its receipt gives the period but not the day it
	// was paid, and a registration for a vehicle kept off the road never
	// lapses.
	f = renewal()
	f.IssuedOn, f.ExpiresOn = nil, nil
	if err := f.Normalize(); err != nil {
		t.Errorf("Normalize() without issue and expiry dates error = %v", err)
	}
}
