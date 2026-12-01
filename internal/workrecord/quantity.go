package workrecord

import (
	"database/sql/driver"
	"fmt"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/decimal"
)

// QuantityScale is the decimal places a line's quantity keeps, those of
// work_record_lines.quantity, numeric(10, 3).
const QuantityScale = 3

// MaxQuantity is the largest quantity the column holds, 9999999.999.
const MaxQuantity Quantity = 9_999_999_999

// Quantity is an exact count of a line's unit in thousandths, so 1.5 quarts
// is 1500. It is an integer rather than a float so that a quantity is never
// rounded on its way to or from the database, and it carries its own scale
// through its JSON and SQL methods, which a bare int64 could not.
type Quantity int64

// badQuantity is a refused quantity's problem. It never repeats the input.
var badQuantity = fmt.Sprintf("must be a number with at most %d decimal places", QuantityScale)

// String writes q as its shortest exact decimal, such as 1.5.
func (q Quantity) String() string { return decimal.FormatShortest(int64(q), QuantityScale) }

// MarshalJSON writes q as a JSON number, such as 1.5.
func (q Quantity) MarshalJSON() ([]byte, error) { return []byte(q.String()), nil }

// UnmarshalJSON reads a JSON number with at most three decimal places that
// aren't zero, so 1.5000 reads and 1.2345 does not. A JSON null leaves q
// unchanged. A string, even "2", and an exponent are refused with a
// *[check.Error] that names no field, so the decoder can name it: one
// spelling per value keeps every client honest.
func (q *Quantity) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	value, err := decimal.ParseExact(string(b), QuantityScale)
	if err != nil {
		return &check.Error{Problem: badQuantity}
	}
	*q = Quantity(value)
	return nil
}

// Value writes q as decimal text, which PostgreSQL stores in the numeric
// column exactly.
func (q Quantity) Value() (driver.Value, error) {
	return decimal.FormatScaled(int64(q), QuantityScale), nil
}

// Scan reads the numeric column, which the driver hands over as text. NaN
// and anything beyond three decimal places are refused rather than rounded;
// a NULL quantity scans into a *Quantity as nil.
func (q *Quantity) Scan(src any) error {
	var text string
	switch v := src.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return fmt.Errorf("workrecord: can't scan a quantity from %T; scan a nullable quantity into a *Quantity", src)
	}
	value, err := decimal.ParseExact(text, QuantityScale)
	if err != nil {
		return fmt.Errorf("workrecord: the database holds a quantity that is not an exact decimal at scale %d", QuantityScale)
	}
	*q = Quantity(value)
	return nil
}
