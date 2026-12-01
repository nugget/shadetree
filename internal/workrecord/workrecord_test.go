package workrecord_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/workrecord"
)

func ptr[T any](v T) *T { return &v }

func TestNormalize(t *testing.T) {
	t.Parallel()
	base := func() workrecord.Fields {
		return workrecord.Fields{VehicleID: 1, OccurredOn: ptr(civil.MustParse("2024-01-01"))}
	}
	quantity := func(q workrecord.Quantity) []workrecord.Line { return []workrecord.Line{{Quantity: &q}} }
	tests := []struct {
		name  string
		edit  func(*workrecord.Fields)
		field string // empty when the fields are valid
	}{
		{name: "valid with defaults", edit: func(*workrecord.Fields) {}},
		{name: "planned without a date", edit: func(f *workrecord.Fields) { f.Status, f.OccurredOn = workrecord.StatusPlanned, nil }},
		{name: "notes with line breaks and tabs", edit: func(f *workrecord.Fields) { f.Notes = "a\r\nb\tc" }},
		{name: "quantity at the limit", edit: func(f *workrecord.Fields) { f.Lines = quantity(workrecord.MaxQuantity) }},
		{name: "details null", edit: func(f *workrecord.Fields) { f.Details = json.RawMessage(`null`) }},
		{name: "no vehicle", edit: func(f *workrecord.Fields) { f.VehicleID = 0 }, field: "vehicle_id"},
		{name: "unknown status", edit: func(f *workrecord.Fields) { f.Status = "finished" }, field: "status"},
		{name: "unknown kind", edit: func(f *workrecord.Fields) { f.Kind = "maintenance" }, field: "kind"},
		{name: "done without a date", edit: func(f *workrecord.Fields) { f.OccurredOn = nil }, field: "occurred_on"},
		{name: "date before 1900", edit: func(f *workrecord.Fields) { f.OccurredOn = ptr(civil.MustParse("0204-02-13")) }, field: "occurred_on"},
		{name: "the zero Date", edit: func(f *workrecord.Fields) { f.OccurredOn = &civil.Date{} }, field: "occurred_on"},
		{name: "negative odometer", edit: func(f *workrecord.Fields) { f.Odometer = ptr(int64(-1)) }, field: "odometer"},
		{name: "odometer too large", edit: func(f *workrecord.Fields) { f.Odometer = ptr(int64(1) << 31) }, field: "odometer"},
		{name: "negative cost", edit: func(f *workrecord.Fields) { f.CostCents = ptr(int64(-1)) }, field: "cost_cents"},
		{name: "control character", edit: func(f *workrecord.Fields) { f.Description = "bell\a" }, field: "description"},
		{name: "line break in a short field", edit: func(f *workrecord.Fields) { f.Vendor = "a\nb" }, field: "vendor"},
		{name: "long text", edit: func(f *workrecord.Fields) { f.Description = strings.Repeat("x", 501) }, field: "description"},
		{name: "invalid UTF-8", edit: func(f *workrecord.Fields) { f.InvoiceNumber = "\xff" }, field: "invoice_number"},
		{name: "NUL in notes", edit: func(f *workrecord.Fields) { f.Notes = "a\x00b" }, field: "notes"},
		{name: "long notes", edit: func(f *workrecord.Fields) { f.Notes = strings.Repeat("x", 20001) }, field: "notes"},
		{name: "details array", edit: func(f *workrecord.Fields) { f.Details = json.RawMessage(`[]`) }, field: "details"},
		{name: "details not JSON", edit: func(f *workrecord.Fields) { f.Details = json.RawMessage(`{`) }, field: "details"},
		{name: "unpaired surrogate in details", edit: func(f *workrecord.Fields) {
			f.Details = json.RawMessage(`{"note": "\ud800"}`)
		}, field: "details"},
		{name: "invalid UTF-8 in details", edit: func(f *workrecord.Fields) {
			f.Details = json.RawMessage("{\"note\": \"\xff\"}")
		}, field: "details"},
		{name: "unknown line kind", edit: func(f *workrecord.Fields) {
			f.Lines = []workrecord.Line{{Kind: "labour"}}
		}, field: "lines[0].kind"},
		{name: "negative quantity", edit: func(f *workrecord.Fields) {
			f.Lines = append([]workrecord.Line{{}}, quantity(-1000)...)
		}, field: "lines[1].quantity"},
		{name: "quantity too large", edit: func(f *workrecord.Fields) { f.Lines = quantity(workrecord.MaxQuantity + 1) }, field: "lines[0].quantity"},
		{name: "control character in a line", edit: func(f *workrecord.Fields) {
			f.Lines = []workrecord.Line{{PartNumber: "x\ty"}}
		}, field: "lines[0].part_number"},
		{name: "too many lines", edit: func(f *workrecord.Fields) { f.Lines = make([]workrecord.Line, 1001) }, field: "lines"},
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

// TestNormalizeDefaultsAndLines checks what Normalize changes: the defaults
// it applies, and that it changes a copy of the lines.
func TestNormalizeDefaultsAndLines(t *testing.T) {
	t.Parallel()
	lines := []workrecord.Line{{Description: " Battery "}}
	f := workrecord.Fields{VehicleID: 1, OccurredOn: ptr(civil.MustParse("2024-01-01")), Lines: lines}
	if err := f.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if f.Status != workrecord.StatusDone || f.Kind != workrecord.KindService || f.Lines[0].Kind != workrecord.LinePart ||
		f.Lines[0].Description != "Battery" || string(f.Details) != "{}" {
		t.Fatalf("Normalize() left %+v", f)
	}
	if lines[0].Description != " Battery " || lines[0].Kind != "" {
		t.Fatalf("Normalize() changed the caller's lines to %+v", lines[0])
	}
}

func TestEnumerations(t *testing.T) {
	t.Parallel()
	for _, s := range workrecord.Statuses() {
		if !s.Valid() {
			t.Errorf("status %q is listed but not Valid", s)
		}
	}
	for _, k := range workrecord.Kinds() {
		if !k.Valid() {
			t.Errorf("kind %q is listed but not Valid", k)
		}
	}
	for _, k := range workrecord.LineKinds() {
		if !k.Valid() {
			t.Errorf("line kind %q is listed but not Valid", k)
		}
	}
	if workrecord.Status("Done").Valid() || workrecord.Kind("").Valid() || workrecord.LineKind("labour").Valid() {
		t.Error("an unlisted value is Valid")
	}
}

func TestQuantityJSON(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]workrecord.Quantity{
		`1.5`: 1500, `1.500`: 1500, `1.5000`: 1500, `0.001`: 1, `2`: 2000, `9999999.999`: 9999999999, `0`: 0,
	} {
		var q workrecord.Quantity
		if err := json.Unmarshal([]byte(raw), &q); err != nil || q != want {
			t.Errorf("Unmarshal(%s) = %d, %v; want %d", raw, q, err, want)
		}
	}
	for _, raw := range []string{`"2"`, `true`, `1e3`, `1.2345`, `99999999999999999999`, `{}`} {
		var q workrecord.Quantity
		err := json.Unmarshal([]byte(raw), &q)
		var invalid *check.Error
		if !errors.As(err, &invalid) || invalid.Problem != "must be a number with at most 3 decimal places" {
			t.Errorf("Unmarshal(%s) error = %v, want the quantity problem", raw, err)
		}
	}
	var p *workrecord.Quantity
	if err := json.Unmarshal([]byte(`null`), &p); err != nil || p != nil {
		t.Errorf("Unmarshal(null into *Quantity) = %v, %v; want nil", p, err)
	}
	for q, want := range map[workrecord.Quantity]string{1500: "1.5", 2000: "2", 1: "0.001", -250: "-0.25"} {
		if got, err := json.Marshal(q); err != nil || string(got) != want {
			t.Errorf("Marshal(%d) = %s, %v; want %s", q, got, err, want)
		}
	}
}

func TestQuantitySQL(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]workrecord.Quantity{"1.500": 1500, "-0.010": -10, "9999999.999": 9999999999} {
		var q workrecord.Quantity
		if err := q.Scan(src); err != nil || q != want {
			t.Errorf("Scan(%q) = %d, %v; want %d", src, q, err, want)
		}
	}
	for _, src := range []any{"NaN", "1.2345", nil, 1.5} {
		var q workrecord.Quantity
		if err := q.Scan(src); err == nil {
			t.Errorf("Scan(%v) succeeded, want an error", src)
		}
	}
	if v, err := workrecord.Quantity(1500).Value(); err != nil || v != "1.500" {
		t.Errorf("Value() = %v, %v; want 1.500", v, err)
	}
}

// ExampleWorkRecord shows a stored work record's JSON, which is what the API
// sends and what change events record.
func ExampleWorkRecord() {
	quarts := workrecord.Quantity(5500)
	r := workrecord.WorkRecord{
		ID: 12,
		Fields: workrecord.Fields{VehicleID: 3, Status: workrecord.StatusDone, Kind: workrecord.KindService,
			OccurredOn: ptr(civil.MustParse("2024-02-13")), Odometer: ptr(int64(22549)), Vendor: "Example Motors",
			CostCents: ptr(int64(8950)), Details: json.RawMessage(`{}`),
			Lines: []workrecord.Line{{Kind: workrecord.LinePart, Description: "Oil", Quantity: &quarts, Unit: "qt"}}},
		CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		UpdatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	out, err := json.Marshal(r)
	fmt.Println(string(out), err)
	// Output:
	// {"id":12,"vehicle_id":3,"status":"done","kind":"service","occurred_on":"2024-02-13","odometer":22549,"description":"","vendor":"Example Motors","invoice_number":"","cost_cents":8950,"notes":"","details":{},"lines":[{"kind":"part","description":"Oil","part_number":"","quantity":5.5,"unit":"qt","cost_cents":null,"job":""}],"import_source":null,"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05Z"} <nil>
}
