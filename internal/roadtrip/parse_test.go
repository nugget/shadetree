package roadtrip_test

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/roadtrip"
)

// fuelHeader is Road Trip's FUEL RECORDS header row.
var fuelHeader = []string{
	"Odometer (mi)", "Trip Distance", "Date", "Fill Amount", "Fill Units", "Price per Unit", "Total Price",
	"Partial Fill", "MPG", "Note", "Octane", "Location", "Payment", "Conditions", "Reset", "Categories", "Flags",
	"Currency Code", "Currency Rate", "Latitude", "Longitude", "ID", "Trip Comp Fuel Economy",
	"Trip Comp Avg. Speed", "Trip Comp Temperature", "Trip Comp Drive Time", "Tank Number",
}

// fill is one synthetic fuel record; empty fields stay blank.
type fill struct {
	odometer, date, amount, units, price, total, partial, mpg, note, octane, location, reset string
}

func (f fill) record() []string {
	units := f.units
	if units == "" {
		units = "Gal"
	}
	record := make([]string, len(fuelHeader))
	values := map[string]string{
		"Odometer (mi)": f.odometer, "Date": f.date, "Fill Amount": f.amount, "Fill Units": units,
		"Price per Unit": f.price, "Total Price": f.total, "Partial Fill": f.partial, "MPG": f.mpg,
		"Note": f.note, "Octane": f.octane, "Location": f.location, "Reset": f.reset,
		"Latitude": "1.5", "Longitude": "-2.5",
	}
	for i, column := range fuelHeader {
		record[i] = values[column]
	}
	return record
}

// export builds a synthetic Road Trip CSV export.
func export(t testing.TB, vehicle, units string, fills ...fill) string {
	t.Helper()
	var out bytes.Buffer
	out.WriteString("ROAD TRIP CSV \",.\"\nVersion,Language\n1500,en\n\n")
	writer := csv.NewWriter(&out)
	write := func(records ...[]string) {
		if err := writer.WriteAll(records); err != nil {
			t.Fatalf("write synthetic export: %v", err)
		}
		out.WriteString("\n")
	}
	records := [][]string{{"FUEL RECORDS"}, fuelHeader}
	for _, f := range fills {
		records = append(records, f.record())
	}
	write(records...)
	write([]string{"MAINTENANCE RECORDS"}, []string{"Description", "Date", "Odometer (mi.)"}, []string{"Oil", "2024-1-1", "10"})
	write([]string{"VEHICLE"}, []string{"Name", "Odometer", "Units", "Notes", "FuelUnits"}, []string{vehicle, "0", units, "", "0"})
	write([]string{"TIRE LOG"}, []string{"Name", "Start Date"})
	return out.String()
}

func TestParse(t *testing.T) {
	t.Parallel()
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatalf("load timezone: %v", err)
	}
	ptr := func(v fuel.UnitPrice) *fuel.UnitPrice { return &v }
	cost := int64(3502)
	mpg := func(v float64) *float64 { return &v }
	text := export(t, " Test Roadster ", "MPG",
		fill{odometer: "1000", date: "2024-3-5 9:07", amount: "10.1255", price: "3.459", total: "35.02",
			octane: "91 Octane", location: " Example Station ", note: "First\nfill", reset: "Reset"},
		fill{odometer: "1210.5", date: "2024-3-20", amount: "5", partial: "Partial", mpg: "30.1"},
	)
	got, err := roadtrip.Parse(strings.NewReader("\uFEFF"+text), chicago)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	want := roadtrip.Export{Vehicle: "Test Roadster", Fills: []roadtrip.Fill{
		{Number: 1, FilledAt: time.Date(2024, 3, 5, 9, 7, 0, 0, chicago), Odometer: 1000, Volume: 101255,
			UnitPrice: ptr(fuel.UnitPrice(34590)), CostCents: &cost, FollowsMissedFill: true, FuelGrade: "91 Octane",
			Station: "Example Station", Notes: "First\nfill"},
		{Number: 2, FilledAt: time.Date(2024, 3, 20, 0, 0, 0, 0, chicago), Odometer: 1211, Rounded: true,
			Volume: 50000, Partial: true, MPG: mpg(30.1)},
	}}
	for i := range got.Fills {
		if !got.Fills[i].FilledAt.Equal(want.Fills[i].FilledAt) {
			t.Errorf("fill %d FilledAt = %v, want %v", i+1, got.Fills[i].FilledAt, want.Fills[i].FilledAt)
		}
		got.Fills[i].FilledAt, want.Fills[i].FilledAt = time.Time{}, time.Time{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse() =\n%+v\nwant\n%+v", got, want)
	}
}

// TestParseNoFills checks that a fuel header with no rows is an export with
// no fills.
func TestParseNoFills(t *testing.T) {
	t.Parallel()
	got, err := roadtrip.Parse(strings.NewReader(export(t, "Car", "MPG")), time.UTC)
	if err != nil || got.Vehicle != "Car" || len(got.Fills) != 0 {
		t.Fatalf("Parse() = %+v, %v; want vehicle Car with no fills", got, err)
	}
}

func TestParseRejects(t *testing.T) {
	t.Parallel()
	good := fill{odometer: "1000", date: "2024-3-5 9:07", amount: "10"}
	with := func(change func(*fill)) fill { f := good; change(&f); return f }
	tests := []struct {
		name    string
		text    string
		nilLoc  bool
		wantErr string
	}{
		{name: "nil timezone", text: export(t, "Car", "MPG", good), nilLoc: true, wantErr: "garage timezone is nil"},
		{name: "not an export", text: "Odometer,Date\n1,2\n", wantErr: "not a Road Trip CSV export"},
		{name: "no vehicle", text: "ROAD TRIP CSV \",.\"\nFUEL RECORDS\nOdometer (mi)\n", wantErr: "no VEHICLE row"},
		{name: "no fuel section", text: "ROAD TRIP CSV \",.\"\nVEHICLE\nName,Units\nCar,MPG\n", wantErr: "no FUEL RECORDS header"},
		{
			name:    "fuel heading without a header",
			text:    "ROAD TRIP CSV \",.\"\nFUEL RECORDS\n\nVEHICLE\nName,Units\nCar,MPG\n",
			wantErr: "no FUEL RECORDS header",
		},
		{name: "metric vehicle", text: export(t, "Car", "L/100km", good), wantErr: `records "L/100km"`},
		{name: "litres", text: export(t, "Car", "MPG", with(func(f *fill) { f.units = "L" })), wantErr: "fuel record 1: Fill Units"},
		{name: "bad date", text: export(t, "Car", "MPG", good, with(func(f *fill) { f.date = "03/05/2024" })), wantErr: "fuel record 2: Date"},
		{name: "unknown partial marker", text: export(t, "Car", "MPG", with(func(f *fill) { f.partial = "Yes" })), wantErr: "Partial Fill"},
		{name: "unknown reset marker", text: export(t, "Car", "MPG", with(func(f *fill) { f.reset = "1" })), wantErr: "Reset"},
		{name: "zero fill", text: export(t, "Car", "MPG", with(func(f *fill) { f.amount = "0.00001" })), wantErr: "not positive"},
		{name: "negative price", text: export(t, "Car", "MPG", with(func(f *fill) { f.price = "-3" })), wantErr: "Price per Unit"},
		{name: "bad MPG", text: export(t, "Car", "MPG", with(func(f *fill) { f.mpg = "fast" })), wantErr: "MPG"},
		{
			// Without the check, the unknown section's rows would be read as
			// a fuel record of the same width.
			name: "unknown section after fuel",
			text: strings.Replace(export(t, "Car", "MPG", good), "MAINTENANCE RECORDS",
				"SERVICE LOG\n"+strings.Join(fuelHeader, ",")+"\n"+strings.Join(good.record(), ",")+"\n\nMAINTENANCE RECORDS", 1),
			wantErr: `unknown "SERVICE LOG" section`,
		},
		{
			name:    "unknown section before vehicle",
			text:    strings.Replace(export(t, "Car", "MPG", good), "VEHICLE", "FUEL RECORDS 2\nA,B\n1,2\n\nVEHICLE", 1),
			wantErr: `unknown "FUEL RECORDS 2" section`,
		},
		{
			name:    "duplicate section",
			text:    strings.Replace(export(t, "Car", "MPG", good), "TIRE LOG", "FUEL RECORDS", 1),
			wantErr: "two FUEL RECORDS sections",
		},
		{
			name:    "missing column",
			text:    strings.Replace(export(t, "Car", "MPG", good), "Octane", "Grade", 1),
			wantErr: `no "Octane" column`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			loc := time.UTC
			if test.nilLoc {
				loc = nil
			}
			_, err := roadtrip.Parse(strings.NewReader(test.text), loc)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("Parse() error = %v, want %q", err, test.wantErr)
			}
		})
	}
}

func TestReadMapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		text    string
		want    roadtrip.Mapping
		wantErr string
	}{
		{
			name: "valid",
			text: `{"Test Roadster ": 1, "Old Hatch": "skip"}`,
			want: roadtrip.Mapping{"Test Roadster": 1, "Old Hatch": 0},
		},
		{name: "empty", text: `{}`, wantErr: "lists no vehicles"},
		{name: "zero ID", text: `{"Car": 0}`, wantErr: "must map to"},
		{name: "unknown word", text: `{"Car": "roadtrip-only"}`, wantErr: "must map to"},
		{name: "numeric string", text: `{"Car": "7"}`, wantErr: "must map to"},
		{name: "fractional ID", text: `{"Car": 7.5}`, wantErr: "must map to"},
		{name: "names collide when trimmed", text: `{"Car": 1, "Car ": 2}`, wantErr: "listed twice"},
		{name: "name repeated exactly", text: `{"Car": 1, "Car": 2}`, wantErr: `"Car" is blank or listed twice`},
		{name: "name repeated with the same value", text: `{"Car": 1, "Car": 1}`, wantErr: "listed twice"},
		{name: "name repeated after trimming", text: `{" Car": "skip", "Car\t": 2}`, wantErr: "listed twice"},
		{name: "blank name", text: `{" ": 1}`, wantErr: "blank or listed twice"},
		{name: "truncated", text: `{"Car": 1`, wantErr: "read vehicle mapping"},
		{name: "not an object", text: `[1]`, wantErr: "read vehicle mapping"},
		{name: "trailing data", text: `{"Car": 1} {}`, wantErr: "unexpected data"},
		{name: "trailing bracket", text: `{"Car": 1}]`, wantErr: "unexpected data"},
		{name: "trailing brace", text: `{"Car": 1}}`, wantErr: "unexpected data"},
		{name: "trailing whitespace", text: "{\"Car\": 1}\n\n", want: roadtrip.Mapping{"Car": 1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := roadtrip.ReadMapping(strings.NewReader(test.text))
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("ReadMapping() error = %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("ReadMapping() = %v, %v; want %v", got, err, test.want)
			}
		})
	}
}

// TestReadMappingReadError checks that a failure to read the mapping, before
// or after its object, is returned wrapped rather than reported as bad JSON.
func TestReadMappingReadError(t *testing.T) {
	t.Parallel()
	errRead := errors.New("synthetic read failure")
	tests := []struct {
		name string
		text string
	}{
		{name: "inside the object", text: `{"Car": `},
		{name: "after the object", text: `{"Car": 1}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			r := io.MultiReader(strings.NewReader(test.text), iotest.ErrReader(errRead))
			_, err := roadtrip.ReadMapping(r)
			if !errors.Is(err, errRead) || strings.Contains(err.Error(), "unexpected data") {
				t.Fatalf("ReadMapping() error = %v, want it to wrap %v", err, errRead)
			}
		})
	}
}
