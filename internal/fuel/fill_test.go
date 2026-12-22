package fuel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func decode[T any](t *testing.T, input string) T {
	t.Helper()
	var v T
	dec := json.NewDecoder(strings.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func encode(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const minimal = `{"vehicle_id":"00000000-0000-0000-0000-000000000002","filled_on":"2026-01-01","volume":12.0000,"volume_unit":"L"}`

func TestFillDefaults(t *testing.T) {
	f := decode[Fill](t, minimal)
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSuffix(minimal, "}") + `,"partial":false,"fuel_economy_reset":false}`
	if encode(t, f) != want {
		t.Fatal("omitted fields gained values or the default flags disappeared")
	}
	dec := json.NewDecoder(strings.NewReader(`{"unit_price":1.00}`))
	dec.DisallowUnknownFields()
	if dec.Decode(&f) == nil {
		t.Fatal("accepted a writable unit price")
	}
}

func TestFillValidation(t *testing.T) {
	base := decode[Fill](t, minimal)
	for _, tt := range []struct {
		name  string
		input string
		valid bool
	}{
		{"unknown vehicle", `{"vehicle_id":null}`, false},
		{"missing day", `{"filled_on":null}`, false},
		{"infinite day", `{"filled_on":"infinity"}`, false},
		{"submicrosecond", `{"filled_at":"2026-01-01T00:00:00.0000001Z"}`, false},
		{"US gallons", `{"volume_unit":"gal_us","currency":"USD"}`, true},
		{"imperial gallons", `{"volume_unit":"gal_imperial","currency":"GBP"}`, true},
		{"ambiguous gallon", `{"volume_unit":"gal"}`, false},
		{"missing volume", `{"volume":null}`, false},
		{"zero volume", `{"volume":0}`, false},
		{"negative volume", `{"volume":-1}`, false},
		{"not a number", `{"volume":"NaN"}`, false},
		{"fractional overflow", `{"volume":1.00001}`, false},
		{"whole overflow", `{"volume":1e5}`, false},
		{"maximums", `{"volume":99999.9999,"cost":9999999999.9999}`, true},
		{"nonfinite cost", `{"cost":"Infinity"}`, false},
		{"cost overflow", `{"cost":10000000000}`, false},
		{"negative cost", `{"cost":-1}`, false},
		{"unknown currency", `{"cost":0}`, true},
		{"historical currency", `{"currency":"DEM"}`, true},
		{"unassigned currency", `{"currency":"ZZZ"}`, false},
		{"no currency marker", `{"currency":"XXX"}`, false},
		{"test code", `{"currency":"XTS"}`, false},
		{"lowercase currency", `{"currency":"usd"}`, false},
		{"currency symbol", `{"currency":"$"}`, false},
		{"incomplete coordinates", `{"longitude":0}`, false},
		{"accuracy without position", `{"location_accuracy_m":1.25}`, false},
		{"source without position", `{"location_source":"device"}`, false},
		{"bounds", `{"latitude":-90,"longitude":180.000000}`, true},
		{"opposite bounds", `{"latitude":90,"longitude":-1.8e2}`, true},
		{"latitude out of range", `{"latitude":-90.000001,"longitude":0}`, false},
		{"longitude out of range", `{"latitude":0,"longitude":180.000001}`, false},
		{"excess precision", `{"latitude":1.2345678,"longitude":0}`, false},
		{"negative radius", `{"latitude":0,"longitude":0,"location_accuracy_m":-1}`, false},
		{"below sea level", `{"elevation_m":-1.25,"temperature_c":-5.75}`, true},
		{"elevation overflow", `{"elevation_m":-1000000}`, false},
		{"temperature overflow", `{"temperature_c":-1000}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := base
			if err := json.Unmarshal([]byte(tt.input), &f); err != nil {
				t.Fatal(err)
			}
			if err := f.Validate(); (err == nil) != tt.valid {
				t.Fatalf("Validate() = %v, want valid %t", err, tt.valid)
			}
		})
	}
	base.OdometerReadingID = &pgtype.UUID{}
	if base.Validate() == nil {
		t.Fatal("accepted empty reading ID")
	}
}
