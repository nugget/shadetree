package vehicle

import "testing"

func TestRegistrationValidation(t *testing.T) {
	t.Parallel()
	const vehicle = `{"vehicle_id":"00000000-0000-0000-0000-000000000001",`
	for _, tc := range []struct {
		name, input string
		valid       bool
	}{
		{"missing vehicle", `{"expires_on":"2027-01-31"}`, false},
		{"sticker only", vehicle + `"expires_on":"2027-01-31"}`, true},
		{"undated", vehicle + `"jurisdiction":"US-TX","notes":"source omits dates"}`, true},
		{"early issue", vehicle + `"issued_on":"2026-12-01","starts_on":"2027-02-01","expires_on":"2028-01-31"}`, true},
		{"one day", vehicle + `"starts_on":"2026-12-01","expires_on":"2026-12-01"}`, true},
		{"reversed", vehicle + `"starts_on":"2026-12-01","expires_on":"2026-11-30"}`, false},
		{"infinite", vehicle + `"remind_on":"infinity"}`, false},
		{"historical", vehicle + `"currency":"DEM","cost":9999999999.9999}`, true},
		{"unknown currency", vehicle + `"currency":"ZZZ"}`, false},
		{"negative", vehicle + `"cost":-1}`, false},
		{"scale", vehicle + `"cost":1.23456}`, false},
		{"overflow", vehicle + `"cost":10000000000}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := decode[Registration](t, tc.input)
			if err := v.Validate(); (err == nil) != tc.valid {
				t.Fatalf("Validate() = %v, want valid %t", err, tc.valid)
			}
		})
	}
}
