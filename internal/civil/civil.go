// Package civil holds Date, a calendar day with no time of day and no time
// zone: the day a car was bought or a repair was done, which must read the
// same in every zone it is viewed from. A time.Time at midnight would shift
// to the previous day for a viewer west of where it was written.
package civil

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nugget/shadetree/internal/check"
)

// Date is a day from 0001-01-01 to 9999-12-31. Its fields are unexported so
// that only [Parse], [MustParse] and decoding make one, and every Date other
// than the zero value is a real day. The zero Date is no day at all: it
// refuses to encode, so a forgotten date fails loudly instead of being
// written as some arbitrary day. Use *Date where a date may be unrecorded.
// Dates compare with ==.
type Date struct {
	year  int
	month time.Month
	day   int
}

// badDate is every refusal's problem. It never repeats the input, which
// may be a client's text.
const badDate = "must be a date as YYYY-MM-DD"

// Parse reads text as YYYY-MM-DD, with a four-digit year from 0001. Anything
// else, including an impossible day such as 2023-02-29, an unpadded month,
// or surrounding space, returns a *[check.Error] with no Field, so the
// caller can name the field.
func Parse(text string) (Date, error) {
	t, err := time.Parse(time.DateOnly, text)
	if err != nil || t.Year() < 1 {
		return Date{}, &check.Error{Problem: badDate}
	}
	return Date{year: t.Year(), month: t.Month(), day: t.Day()}, nil
}

// MustParse is [Parse] for dates written into code, such as tests and
// examples. It panics on anything Parse refuses.
func MustParse(text string) Date {
	d, err := Parse(text)
	if err != nil {
		panic("civil.MustParse: not a date as YYYY-MM-DD")
	}
	return d
}

// Check is the rule every written date follows: nil, an unrecorded date,
// passes, and anything else must be a real day no earlier than
// [check.EarliestYear]. It returns a *[check.Error] naming field.
func Check(field string, d *Date) error {
	switch {
	case d == nil:
		return nil
	case d.IsZero():
		return &check.Error{Field: field, Problem: badDate}
	default:
		return check.DateYear(field, d.year)
	}
}

// IsZero reports whether d is the zero Date, which is no day.
func (d Date) IsZero() bool { return d == Date{} }

// Year returns d's year, or 0 for the zero Date.
func (d Date) Year() int { return d.year }

// Month returns d's month, or 0 for the zero Date.
func (d Date) Month() time.Month { return d.month }

// Day returns d's day of the month, or 0 for the zero Date.
func (d Date) Day() int { return d.day }

// Compare returns -1 when d is before e, 1 when it is after, and 0 when
// they are the same day.
func (d Date) Compare(e Date) int {
	switch {
	case d.year != e.year:
		return compare(d.year, e.year)
	case d.month != e.month:
		return compare(int(d.month), int(e.month))
	default:
		return compare(d.day, e.day)
	}
}

func compare(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// Before reports whether d is before e.
func (d Date) Before(e Date) bool { return d.Compare(e) < 0 }

// String returns d as YYYY-MM-DD, and 0000-00-00 for the zero Date so that
// a test failure still reads clearly.
func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.year, int(d.month), d.day) }

// errZero refuses to write the zero Date anywhere.
var errZero = errors.New("civil: the zero Date is not a day")

// MarshalJSON writes d as a JSON string, "YYYY-MM-DD". The zero Date is an
// error; an unrecorded date is a nil *Date, which encodes as null.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return nil, errZero
	}
	return []byte(`"` + d.String() + `"`), nil
}

// UnmarshalJSON reads a JSON string holding YYYY-MM-DD. A JSON null leaves d
// unchanged. Any other value, a number such as 20240213 included, returns
// the same *[check.Error] that [Parse] does.
func (d *Date) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	var text string
	if len(b) == 0 || b[0] != '"' || json.Unmarshal(b, &text) != nil {
		return &check.Error{Problem: badDate}
	}
	parsed, err := Parse(text)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// Scan reads a PostgreSQL date, which the driver hands over as a time.Time
// at midnight. A NULL is an error: scan a nullable column into a *Date,
// whose nil stands for NULL. So are the special values infinity and
// -infinity, and a year outside 1 to 9999, which no Date can hold.
func (d *Date) Scan(src any) error {
	t, ok := src.(time.Time)
	if !ok {
		return fmt.Errorf("civil: can't scan a date from %T; scan a nullable date into a *Date", src)
	}
	year, month, day := t.Date()
	if year < 1 || year > 9999 {
		return errors.New("civil: the database holds a date outside years 1 to 9999")
	}
	*d = Date{year: year, month: month, day: day}
	return nil
}

// Value writes d as a time.Time at midnight UTC, which the driver stores as
// that calendar day. The zero Date is an error rather than some arbitrary
// day; a nil *Date is written as NULL.
func (d Date) Value() (driver.Value, error) {
	if d.IsZero() {
		return nil, errZero
	}
	return time.Date(d.year, d.month, d.day, 0, 0, 0, 0, time.UTC), nil
}
