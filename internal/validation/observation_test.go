package validation

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestObservationTime(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, date, instant, zone string
		valid                     bool
	}{
		{"date only", "2026-01-01", "", "", true},
		{"zone without clock", "2026-01-01", "", "America/Chicago", true},
		{"midnight", "2026-01-01", "2026-01-01T00:00:00Z", "UTC", true},
		{"wire offset", "2026-01-01", "2026-01-01T23:30:00-08:00", "", true},
		{"west of UTC", "2026-01-01", "2026-01-02T07:30:00Z", "-08:00", true},
		{"east of UTC", "2026-01-02", "2026-01-01T18:15:00Z", "+05:45", true},
		{"Chicago winter", "2026-01-01", "2026-01-02T05:30:00Z", "America/Chicago", true},
		{"Chicago summer", "2026-07-01", "2026-07-02T05:30:00Z", "America/Chicago", false},
		{"wrong local day", "2026-01-02", "2026-01-02T07:30:00Z", "-08:00", false},
		{"wrong year", "2026-01-01", "1999-01-01T00:00:00Z", "", false},
		{"unknown zone", "2026-01-01", "", "banana", false},
		{"server zone", "2026-01-01", "", "Local", false},
		{"invalid minutes", "2026-01-01", "", "-05:60", false},
		{"invalid hours", "2026-01-01", "", "+24:00", false},
		{"invalid offset", "2026-01-01", "", "+14:01", false},
		{"short offset", "2026-01-01", "", "+05", false},
		{"too precise", "2026-01-01", "2026-01-01T00:00:00.0000001Z", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var day pgtype.Date
			if err := day.Scan(tc.date); err != nil {
				t.Fatal(err)
			}
			var at *time.Time
			if tc.instant != "" {
				parsed, err := time.Parse(time.RFC3339Nano, tc.instant)
				if err != nil {
					t.Fatal(err)
				}
				at = &parsed
			}
			var zone *string
			if tc.zone != "" {
				zone = &tc.zone
			}
			if err := ObservationTime(day, at, zone); (err == nil) != tc.valid {
				t.Fatalf("ObservationTime() = %v, want valid %v", err, tc.valid)
			}
		})
	}
}
