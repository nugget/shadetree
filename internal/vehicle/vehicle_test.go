package vehicle

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	d := json.NewDecoder(strings.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestNewVehicleReceipt(t *testing.T) {
	// Retries from clients predating initial wheel sets hash the profile alone.
	const input = `{"display_name":"Example","model_year":2019,"display_color":"#112233","roof_code":"0001"}`
	for _, request := range []string{input, strings.TrimSuffix(input, "}") + `,"initial_wheel_set":null}`} {
		got, err := json.Marshal(decode[NewVehicle](t, request))
		if err != nil || string(got) != input {
			t.Fatalf("receipt input = %s, want %s, error %v", got, input, err)
		}
	}
}

func TestVehicleValidation(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input string
		valid bool
	}{
		{"name alone", `{"display_name":"Trailer"}`, true},
		{"missing name", `{}`, false},
		{"blank name", `{"display_name":" "}`, false},
		{"unknown unit", `{"display_name":"Car","odometer_unit":null}`, true},
		{"unsupported unit", `{"display_name":"Car","odometer_unit":"mph"}`, false},
		{"mixed case", `{"display_name":"Car","display_color":"#1aB09F"}`, true},
		{"black", `{"display_name":"Car","display_color":"#000000"}`, true},
		{"no color", `{"display_name":"Car","display_color":null}`, true},
		{"blank color", `{"display_name":"Car","display_color":""}`, false},
		{"missing hash", `{"display_name":"Car","display_color":"123456"}`, false},
		{"short color", `{"display_name":"Car","display_color":"#abc"}`, false},
		{"alpha", `{"display_name":"Car","display_color":"#112233ff"}`, false},
		{"nonhex", `{"display_name":"Car","display_color":"#abcdeg"}`, false},
		{"unknown acquisition", `{"display_name":"Car","retired_on":"2025-08-01"}`, true},
		{"same day", `{"display_name":"Car","acquired_on":"2025-08-01","retired_on":"2025-08-01"}`, true},
		{"reversed dates", `{"display_name":"Car","acquired_on":"2025-08-02","retired_on":"2025-08-01"}`, false},
		{"infinite date", `{"display_name":"Car","first_in_service_on":"infinity"}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := decode[Vehicle](t, tt.input)
			if err := v.Validate(); (err == nil) != tt.valid {
				t.Fatalf("Validate() = %v, want valid %t", err, tt.valid)
			}
		})
	}
	v := Vehicle{DisplayName: "Car", OdometerInID: &pgtype.UUID{}}
	if v.Validate() == nil {
		t.Fatal("accepted invalid acquisition reading ID")
	}
	v = Vehicle{DisplayName: "Car", ThumbnailAttachmentID: &pgtype.UUID{}}
	if v.Validate() == nil {
		t.Fatal("accepted invalid thumbnail ID")
	}
}

func TestRecommendedTirePressures(t *testing.T) {
	const front = `"front_tire_pressure":2.30,"tire_pressure_unit":"bar"`
	for _, tt := range []struct {
		name  string
		input string
		valid bool
	}{
		{"front only", front, true},
		{"rear only", `"rear_tire_pressure":260,"tire_pressure_unit":"kPa"`, true},
		{"both axles", `"front_tire_pressure":32.5,"rear_tire_pressure":36,"tire_pressure_unit":"psi"`, true},
		{"source limit", front + `,"tire_pressure_source":"` + strings.Repeat("é", 120) + `"`, true},
		{"unknown unit", `"front_tire_pressure":32`, false},
		{"unsupported unit", `"rear_tire_pressure":2.3,"tire_pressure_unit":"atm"`, false},
		{"unit alone", `"tire_pressure_unit":"psi"`, false},
		{"source alone", `"tire_pressure_source":"Label"`, false},
		{"zero", front + `,"rear_tire_pressure":0`, false},
		{"negative", front + `,"rear_tire_pressure":-1`, false},
		{"not finite", front + `,"rear_tire_pressure":"NaN"`, false},
		{"too large", front + `,"rear_tire_pressure":10000`, false},
		{"excess scale", front + `,"rear_tire_pressure":2.23456`, false},
		{"blank source", front + `,"tire_pressure_source":" "`, false},
		{"multiline source", front + `,"tire_pressure_source":"Door\nlabel"`, false},
		{"long source", front + `,"tire_pressure_source":"` + strings.Repeat("é", 121) + `"`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := decode[Vehicle](t, `{"display_name":"Car",`+tt.input+`}`)
			if err := v.Validate(); (err == nil) != tt.valid {
				t.Fatalf("Validate() = %v, want valid %t", err, tt.valid)
			}
		})
	}
}

func TestOdometerValidation(t *testing.T) {
	base := decode[OdometerReading](t, `{
		"vehicle_id":"00000000-0000-0000-0000-000000000001",
		"observed_on":"2026-01-01","reading":0,"unit":"mi"
	}`)
	for _, tt := range []struct {
		name  string
		input string
		valid bool
	}{
		{"zero", "0", true},
		{"whole", "12000", true},
		{"fraction", "0.0001", true},
		{"maximum", "9999999999.9999", true},
		{"overflow", "10000000000", false},
		{"exponent overflow", "1e10", false},
		{"would round", "0.00001", false},
		{"negative", "-1", false},
		{"missing", "null", false},
		{"not a number", `"NaN"`, false},
		{"infinite", `"Infinity"`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := base
			r.Reading = decode[pgtype.Numeric](t, tt.input)
			if err := r.Validate(); (err == nil) != tt.valid {
				t.Fatalf("Validate() = %v, want valid %t", err, tt.valid)
			}
		})
	}
	for _, input := range []string{
		`{"vehicle_id":null}`, `{"observed_on":null}`, `{"observed_on":"-infinity"}`,
		`{"unit":""}`, `{"unit":"m"}`, `{"observed_at":"2026-01-01T00:00:00.0000001Z"}`,
	} {
		r := base
		if err := json.Unmarshal([]byte(input), &r); err != nil {
			t.Fatal(err)
		}
		if r.Validate() == nil {
			t.Errorf("accepted invalid observation with %s", input)
		}
	}
}
