package validation

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestActualDate(t *testing.T) {
	t.Parallel()
	today := pgtype.Date{Time: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), Valid: true}
	for _, tc := range []struct {
		date string
		ok   bool
	}{
		{"0026-04-15", false},
		{"1884-12-31", false},
		{"1885-01-01", true},
		{"2026-12-31", true},
		{"2027-01-01", true},
		{"2027-01-02", false},
		{"infinity", false},
	} {
		var day pgtype.Date
		if err := day.Scan(tc.date); err != nil {
			t.Fatal(err)
		}
		if err := ActualDate("filled_on", day, today); (err == nil) != tc.ok {
			t.Errorf("date %s returned %v, want accepted %v", tc.date, err, tc.ok)
		}
	}
}
