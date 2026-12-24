package validation

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// FiniteDates checks each supplied date. A nil pointer means an omitted
// optional day. A present value must be valid and finite.
func FiniteDates(days ...*pgtype.Date) bool {
	for _, day := range days {
		if day != nil && (!day.Valid || day.InfinityModifier != pgtype.Finite) {
			return false
		}
	}
	return true
}

// ActualDate checks an observation against a finite workshop day. Allow
// one day ahead for observations in another time zone. Compare the original
// calendar days without converting either to another zone. The field must
// be a fixed JSON field name, never submitted text.
func ActualDate(field string, day, today pgtype.Date) error {
	if !FiniteDates(&day) || day.Time.Year() < 1885 {
		return Error(field + " must be a calendar date in 1885 or later")
	}
	y, m, d := day.Time.Date()
	year, month, date := today.Time.Date()
	if time.Date(y, m, d, 0, 0, 0, 0, time.UTC).After(time.Date(year, month, date+1, 0, 0, 0, 0, time.UTC)) {
		return Error(field + " cannot be more than one day ahead of the workshop date")
	}
	return nil
}
