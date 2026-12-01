package fuel

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/decimal"
)

// VolumeScale and UnitPriceScale are the decimal places that a [Volume] and
// a [UnitPrice] keep, those of the fuel_logs.volume and fuel_logs.unit_price
// columns, numeric(9, 4) and numeric(7, 4). Road Trip records some volumes
// to four places.
const (
	VolumeScale    = 4
	UnitPriceScale = 4
)

// MaxVolume and MaxUnitPrice are the largest values their columns hold,
// 99999.9999 and 999.9999.
const (
	MaxVolume    Volume    = 999_999_999
	MaxUnitPrice UnitPrice = 9_999_999
)

// Volume is an exact amount of fuel in ten-thousandths of the vehicle's
// volume unit, so 10.125 gallons is 101250. Like [UnitPrice], it is an
// integer rather than a float so that it is never rounded on its way to or
// from the database, and it carries its scale through its own JSON and SQL
// methods, which a bare int64 could not.
type Volume int64

// UnitPrice is an exact price per volume unit in ten-thousandths of the
// currency, so 3.459 a gallon is 34590.
type UnitPrice int64

// String writes v as its shortest exact decimal, such as 10.125.
func (v Volume) String() string { return decimal.FormatShortest(int64(v), VolumeScale) }

// MarshalJSON writes v as a JSON number, such as 10.125.
func (v Volume) MarshalJSON() ([]byte, error) { return []byte(v.String()), nil }

// UnmarshalJSON reads a JSON number with at most four decimal places that
// aren't zero. A JSON null leaves v unchanged. A string and an exponent are
// refused with a *[check.Error] that names no field, so the decoder can name
// it.
func (v *Volume) UnmarshalJSON(b []byte) error { return unmarshal(v, b, VolumeScale) }

// Value writes v as decimal text, which PostgreSQL stores in the numeric
// column exactly.
func (v Volume) Value() (driver.Value, error) {
	return decimal.FormatScaled(int64(v), VolumeScale), nil
}

// Scan reads the numeric column, which the driver hands over as text. NaN
// and anything beyond four decimal places are refused rather than rounded.
func (v *Volume) Scan(src any) error { return scan(v, src, VolumeScale) }

// String writes p as its shortest exact decimal, such as 3.459.
func (p UnitPrice) String() string { return decimal.FormatShortest(int64(p), UnitPriceScale) }

// MarshalJSON writes p as a JSON number, such as 3.459.
func (p UnitPrice) MarshalJSON() ([]byte, error) { return []byte(p.String()), nil }

// UnmarshalJSON reads p as [Volume.UnmarshalJSON] reads a volume.
func (p *UnitPrice) UnmarshalJSON(b []byte) error { return unmarshal(p, b, UnitPriceScale) }

// Value writes p as decimal text, which PostgreSQL stores in the numeric
// column exactly.
func (p UnitPrice) Value() (driver.Value, error) {
	return decimal.FormatScaled(int64(p), UnitPriceScale), nil
}

// Scan reads the numeric column as [Volume.Scan] does; a NULL unit price
// scans into a *UnitPrice as nil.
func (p *UnitPrice) Scan(src any) error { return scan(p, src, UnitPriceScale) }

// unmarshal reads a JSON number at scale into dst, as the UnmarshalJSON
// methods document. Its error never repeats the input.
func unmarshal[T ~int64](dst *T, b []byte, scale int) error {
	if string(b) == "null" {
		return nil
	}
	value, err := decimal.ParseExact(string(b), scale)
	if err != nil {
		return &check.Error{Problem: fmt.Sprintf("must be a number with at most %d decimal places", scale)}
	}
	*dst = T(value)
	return nil
}

// scan reads a numeric column at scale into dst, as the Scan methods
// document.
func scan[T ~int64](dst *T, src any, scale int) error {
	var text string
	switch v := src.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return fmt.Errorf("fuel: can't scan a %T into a %T; scan a nullable column into a pointer", src, *dst)
	}
	value, err := decimal.ParseExact(text, scale)
	if err != nil {
		return fmt.Errorf("fuel: the database holds a %T that is not an exact decimal at scale %d", *dst, scale)
	}
	*dst = T(value)
	return nil
}

// Fields is a fill as a person or an importer records it. A nil pointer is
// unrecorded, and so is an empty string. Fields must never get encoding,
// scanning, String, or LogValue methods: Fill embeds it, so such a method
// would be promoted and replace Fill's own. Its rules arrive with fuel
// writes; until then the importers are its only writers.
type Fields struct {
	VehicleID int64 `json:"vehicle_id"`
	// FilledAt is the instant of the fill. Its location carries no meaning;
	// convert it to the garage timezone before showing it.
	FilledAt time.Time `json:"filled_at"`
	// Odometer is the reading in whole units of the vehicle's distance unit.
	Odometer int64 `json:"odometer"`
	// Volume is the fuel added, in the vehicle's volume unit, and positive.
	Volume    Volume     `json:"volume"`
	UnitPrice *UnitPrice `json:"unit_price"`
	// CostCents is the fill's total cost.
	CostCents *int64 `json:"cost_cents"`
	// Partial is true when the tank was not filled to full, so the fill's
	// volume carries forward to the next full fill.
	Partial bool `json:"partial"`
	// FollowsMissedFill is true when at least one fill between the previous
	// recorded fill and this one went unrecorded, so the fuel burned since
	// the previous recorded fill is unknown.
	FollowsMissedFill bool   `json:"follows_missed_fill"`
	FuelGrade         string `json:"fuel_grade"`
	Station           string `json:"station"`
	Notes             string `json:"notes"`
}

// Fill is a fuel log as stored: its Fields and what the server adds. It is
// the single definition of a fill: package store reads these, the pages
// show them, and [Compute] measures them.
type Fill struct {
	ID int64 `json:"id"`
	Fields
	// ImportSource names the importer and source row of an imported fill,
	// as in "roadtrip:fuel:...". It is nil for a fill entered in Shadetree.
	ImportSource *string `json:"import_source"`
	// CreatedAt and UpdatedAt are when the fill was stored and last
	// changed, in UTC.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
