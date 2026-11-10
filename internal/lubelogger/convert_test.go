package lubelogger

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseVehicle(t *testing.T) {
	t.Parallel()
	year := func(y int) *int { return &y }
	tests := []struct {
		name    string
		data    string
		want    Vehicle
		wantErr string
	}{
		{
			name: "complete",
			data: `{"Year": 1999, "Make": " Example ", "Model": "Roadster", "LicensePlate": " TEST-001 ",
				"ExtraFields": [{"Name": "Road Trip CSV", "Value": "Roadster.csv"}, {"Name": "VIN", "Value": " TESTVIN0000000001 "}]}`,
			want: Vehicle{SourceID: 7, Name: "1999 Example Roadster", ModelYear: year(1999), Make: "Example",
				Model: "Roadster", VIN: "TESTVIN0000000001", Plate: "TEST-001"},
		},
		{
			name: "VIN field name in another case",
			data: `{"Make": "Example", "ExtraFields": [{"Name": "vin", "Value": "TESTVIN0000000002"}]}`,
			want: Vehicle{SourceID: 7, Name: "Example", Make: "Example", VIN: "TESTVIN0000000002"},
		},
		{
			name: "no year, make, or model",
			data: `{"Year": 0, "Make": " ", "Model": ""}`,
			want: Vehicle{SourceID: 7, Name: "LubeLogger vehicle 7"},
		},
		{name: "electric", data: `{"Year": 2020, "IsElectric": true}`, wantErr: "is electric"},
		{name: "engine hours", data: `{"UseHours": true}`, wantErr: "engine hours"},
		{name: "year too early", data: `{"Year": 1885}`, wantErr: "outside 1886 to 2100"},
		{name: "fractional year", data: `{"Year": 1999.5}`, wantErr: "not a whole number"},
		{name: "invalid JSON", data: `{"Year": }`, wantErr: "decode"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseVehicle(7, []byte(test.data))
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("parseVehicle() error = %v, want %q", err, test.wantErr)
				}
				if !strings.Contains(err.Error(), "vehicle 7") {
					t.Fatalf("parseVehicle() error %q does not name the vehicle", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseVehicle() error = %v", err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("parseVehicle() = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestParseFill(t *testing.T) {
	t.Parallel()
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatalf("load timezone: %v", err)
	}
	fill := func(notes string) string {
		return `{"Date": "2024-03-05T00:00:00", "Mileage": 1000, "Gallons": 10.125, "Cost": 35.43,
			"IsFillToFull": true, "MissedFuelUp": false, "Notes": ` + notes + `,
			"ExtraFields": [{"Name": "Location", "Value": " Example Station "}]}`
	}
	tests := []struct {
		name       string
		data       string
		want       Fill
		wantSynced bool
		wantErr    string
	}{
		{
			name: "directly entered",
			data: fill(`"Topped off"`),
			want: Fill{SourceID: 9, VehicleSourceID: 3, FilledAt: time.Date(2024, 3, 5, 0, 0, 0, 0, chicago),
				Odometer: 1000, Volume: "10.1250", CostCents: 3543, Station: "Example Station", Notes: "Topped off"},
		},
		{
			name: "partial after a missed fill, rounded",
			data: `{"Date": "2024-11-03T00:00:00", "Mileage": 52.5, "Gallons": 1.00005, "Cost": 4.005,
				"IsFillToFull": false, "MissedFuelUp": true, "Notes": ""}`,
			want: Fill{SourceID: 9, VehicleSourceID: 3, FilledAt: time.Date(2024, 11, 3, 0, 0, 0, 0, chicago),
				Odometer: 53, Volume: "1.0001", CostCents: 401, Partial: true, FollowsMissedFill: true},
		},
		{
			name: "sync suffix text before other lines",
			data: fill(`"5.00 gallons @ $3.00 from Example\nedited later"`),
			want: Fill{SourceID: 9, VehicleSourceID: 3, FilledAt: time.Date(2024, 3, 5, 0, 0, 0, 0, chicago),
				Odometer: 1000, Volume: "10.1250", CostCents: 3543, Station: "Example Station",
				Notes: "5.00 gallons @ $3.00 from Example\nedited later"},
		},
		{name: "synced copy alone", data: fill(`"10.13 gallons @ $3.50 from Example Fuel"`), wantSynced: true},
		{name: "synced copy after a note", data: fill(`"Road trip\nwith friends\n10.13 gallons @ $3.50 from Example Fuel"`), wantSynced: true},
		{name: "synced copy without station", data: fill(`"Road trip\n8.00 gallons @ $3.46 from"`), wantSynced: true},
		{
			name: "suffix-like text not in the sync tool's format",
			data: fill(`"8 gallons @ $3.459 from the can"`),
			want: Fill{SourceID: 9, VehicleSourceID: 3, FilledAt: time.Date(2024, 3, 5, 0, 0, 0, 0, chicago),
				Odometer: 1000, Volume: "10.1250", CostCents: 3543, Station: "Example Station",
				Notes: "8 gallons @ $3.459 from the can"},
		},
		{
			name:       "synced copy is skipped before validation",
			data:       `{"Date": "", "Notes": "8.00 gallons @ $3.46 from Example"}`,
			wantSynced: true,
		},
		{name: "invalid date", data: `{"Date": "03/05/2024", "Mileage": 1, "Gallons": 1, "Cost": 1}`, wantErr: "Date"},
		{name: "missing mileage", data: `{"Date": "2024-03-05T00:00:00", "Gallons": 1, "Cost": 1}`, wantErr: "Mileage"},
		{name: "zero gallons", data: `{"Date": "2024-03-05T00:00:00", "Mileage": 1, "Gallons": 0.00004, "Cost": 1}`, wantErr: "not positive"},
		{name: "negative cost", data: `{"Date": "2024-03-05T00:00:00", "Mileage": 1, "Gallons": 1, "Cost": -1}`, wantErr: "Cost"},
		{name: "exponent", data: `{"Date": "2024-03-05T00:00:00", "Mileage": 1e3, "Gallons": 1, "Cost": 1}`, wantErr: "Mileage"},
		{name: "invalid JSON", data: `[]`, wantErr: "decode"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, synced, err := parseFill(9, 3, []byte(test.data), chicago)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) || !strings.Contains(err.Error(), "fuel record 9") {
					t.Fatalf("parseFill() error = %v, want %q naming record 9", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseFill() error = %v", err)
			}
			if synced != test.wantSynced {
				t.Fatalf("parseFill() synced = %v, want %v", synced, test.wantSynced)
			}
			if !got.FilledAt.Equal(test.want.FilledAt) {
				t.Fatalf("parseFill() FilledAt = %v, want %v", got.FilledAt, test.want.FilledAt)
			}
			got.FilledAt, test.want.FilledAt = time.Time{}, time.Time{}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("parseFill() = %+v, want %+v", got, test.want)
			}
		})
	}
}

// TestParseLocalDate checks that a date is read as the first instant of that
// day in the zone, including days when the zone's clocks change at midnight.
func TestParseLocalDate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		zone, text, want string
	}{
		{zone: "America/Chicago", text: "2024-03-05T00:00:00", want: "2024-03-05T06:00:00Z"},
		{zone: "America/Chicago", text: "2024-03-10T00:00:00", want: "2024-03-10T06:00:00Z"},
		{zone: "America/Chicago", text: "2024-11-03T00:00:00", want: "2024-11-03T05:00:00Z"},
		{zone: "UTC", text: "2024-03-05T00:00:00", want: "2024-03-05T00:00:00Z"},
		// Clocks skip from 00:00 to 01:00, so the day starts at 01:00.
		{zone: "America/Santiago", text: "2024-09-08T00:00:00", want: "2024-09-08T04:00:00Z"},
		{zone: "America/Havana", text: "2024-03-10T00:00:00", want: "2024-03-10T05:00:00Z"},
		{zone: "Atlantic/Azores", text: "2024-03-31T00:00:00", want: "2024-03-31T01:00:00Z"},
		// Clocks fall back from 00:00 to 23:00 the evening before, which
		// repeats that hour, and the day starts at 00:00 in the later offset.
		{zone: "America/Santiago", text: "2024-04-07T00:00:00", want: "2024-04-07T04:00:00Z"},
	}
	for _, test := range tests {
		loc, err := time.LoadLocation(test.zone)
		if err != nil {
			t.Fatalf("load %s: %v", test.zone, err)
		}
		got, err := parseLocalDate(test.text, loc)
		if err != nil {
			t.Errorf("parseLocalDate(%q, %s) error = %v", test.text, test.zone, err)
			continue
		}
		if got.UTC().Format(time.RFC3339) != test.want {
			t.Errorf("parseLocalDate(%q, %s) = %s, want %s", test.text, test.zone, got.UTC().Format(time.RFC3339), test.want)
		}
		if gotDay, wantDay := got.In(loc).Format(time.DateOnly), test.text[:10]; gotDay != wantDay {
			t.Errorf("parseLocalDate(%q, %s) falls on %s in that zone", test.text, test.zone, gotDay)
		}
	}
}

func TestScaledHalfUp(t *testing.T) {
	t.Parallel()
	tests := []struct {
		text    string
		scale   int
		want    int64
		wantErr string
	}{
		{text: "35.43", scale: 2, want: 3543},
		{text: "35.4", scale: 2, want: 3540},
		{text: "35", scale: 2, want: 3500},
		{text: "4.005", scale: 2, want: 401},
		{text: "4.0049", scale: 2, want: 400},
		{text: "0.995", scale: 2, want: 100},
		{text: "1209.5", scale: 0, want: 1210},
		{text: "1209.4999", scale: 0, want: 1209},
		{text: "007.10", scale: 4, want: 71000},
		{text: "9223372036854775807", scale: 0, want: 9223372036854775807},
		{text: "9223372036854775807.5", scale: 0, wantErr: "too large"},
		{text: "92233720368547758.08", scale: 2, wantErr: "too large"},
		{text: "", scale: 2, wantErr: "not a non-negative decimal"},
		{text: "-1", scale: 2, wantErr: "not a non-negative decimal"},
		{text: "1e3", scale: 2, wantErr: "not a non-negative decimal"},
		{text: ".5", scale: 2, wantErr: "not a non-negative decimal"},
		{text: "1.", scale: 2, wantErr: "not a non-negative decimal"},
	}
	for _, test := range tests {
		got, err := scaledHalfUp(test.text, test.scale)
		if test.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Errorf("scaledHalfUp(%q, %d) error = %v, want %q", test.text, test.scale, err, test.wantErr)
			}
			continue
		}
		if err != nil || got != test.want {
			t.Errorf("scaledHalfUp(%q, %d) = %d, %v; want %d", test.text, test.scale, got, err, test.want)
		}
	}
}
