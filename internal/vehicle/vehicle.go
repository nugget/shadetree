// Package vehicle defines a vehicle as Shadetree records it: what a person
// writes, what the server adds when it stores that, and the rules that need
// no database. It is the single definition of a vehicle. Package store saves
// and reads these types, and the API sends and receives them as they are, so
// the struct tags below are both the wire format and the change history's.
package vehicle

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
)

// DistanceUnit is the unit a vehicle's odometer counts in. Readings are
// stored as entered and never converted, so the unit decides what every
// reading on the vehicle means.
type DistanceUnit string

// The distance units.
const (
	Miles      DistanceUnit = "mi"
	Kilometers DistanceUnit = "km"
)

// DistanceUnits returns every DistanceUnit, in a slice the caller owns.
func DistanceUnits() []DistanceUnit { return []DistanceUnit{Miles, Kilometers} }

// Valid reports whether u is one of [DistanceUnits].
func (u DistanceUnit) Valid() bool { return slices.Contains(DistanceUnits(), u) }

// VolumeUnit is the unit a vehicle's fuel is measured in; like distance, it
// is never converted.
type VolumeUnit string

// The volume units.
const (
	USGallons VolumeUnit = "us_gal"
	Liters    VolumeUnit = "l"
)

// VolumeUnits returns every VolumeUnit, in a slice the caller owns.
func VolumeUnits() []VolumeUnit { return []VolumeUnit{USGallons, Liters} }

// Valid reports whether u is one of [VolumeUnits].
func (u VolumeUnit) Valid() bool { return slices.Contains(VolumeUnits(), u) }

const (
	// LatestModelYear catches a mistyped year, such as 20224, while leaving
	// room for vehicles on order.
	LatestModelYear = 2100
	// MaxVIN is the length of a VIN since 1981; older ones are shorter.
	MaxVIN = 17
)

// Fields is a vehicle as a person records it, and so the body of a create or
// a replace. A nil pointer is unrecorded, and so is an empty string. Fields
// must never get encoding, scanning, String, or LogValue methods: Vehicle
// embeds it, so such a method would be promoted and replace Vehicle's own.
type Fields struct {
	// Name is what the garage calls the vehicle, and is required. It, Make,
	// Model, and Plate are short text.
	Name      string `json:"name"`
	ModelYear *int   `json:"model_year"`
	Make      string `json:"make"`
	Model     string `json:"model"`
	// A write through Shadetree keeps VIN to at most 17 letters and digits,
	// since older vehicles have shorter ones, upper-cases VIN and Plate so a
	// match never depends on how someone typed them, and refuses a VIN that
	// another vehicle still in the garage has in any case. An importer
	// stores its source's VIN and plate as they are, so compare VINs
	// ignoring case, and expect an imported vehicle to share one.
	VIN   string `json:"vin"`
	Plate string `json:"plate"`
	// DistanceUnit and VolumeUnit are required. Changing one reinterprets
	// the vehicle's existing readings rather than converting them.
	DistanceUnit DistanceUnit `json:"distance_unit"`
	VolumeUnit   VolumeUnit   `json:"volume_unit"`
	// InServiceOn is when the vehicle first went into service, where
	// time-based schedules start. AcquiredOn and AcquiredOdometer are when,
	// and at what reading, the garage got it, and RetiredOn is when it left,
	// no earlier than AcquiredOn.
	InServiceOn      *civil.Date `json:"in_service_on"`
	AcquiredOn       *civil.Date `json:"acquired_on"`
	AcquiredOdometer *int64      `json:"acquired_odometer"`
	RetiredOn        *civil.Date `json:"retired_on"`
	// Details is a JSON object for anything else worth keeping, such as oil
	// capacity or a paint code, while its shape settles. A stored vehicle
	// always has one, {} when there is nothing in it.
	Details json.RawMessage `json:"details"`
	Notes   string          `json:"notes"`
}

// Vehicle is a vehicle as stored: its Fields and what the server adds. Its
// JSON is what the API answers with and what change events record.
type Vehicle struct {
	ID int64 `json:"id"`
	Fields
	// ImportSource names the importer and source row of an imported
	// vehicle, which only that importer may change. It is nil for a vehicle
	// entered in Shadetree.
	ImportSource *string `json:"import_source"`
	// CreatedAt and UpdatedAt are when the vehicle was stored and last
	// changed, in UTC.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Normalize puts f in the form a vehicle is stored in, with its text
// trimmed, its VIN and plate upper-cased, and missing details as {}, and
// checks every rule that needs no database. It returns the first problem as
// a *[check.Error]. Rules that need the database, such as a VIN no other
// vehicle has, are the store's.
func (f *Fields) Normalize() error {
	for _, text := range []struct {
		field string
		value *string
	}{{"name", &f.Name}, {"make", &f.Make}, {"model", &f.Model}, {"plate", &f.Plate}} {
		if err := check.ShortText(text.field, text.value); err != nil {
			return err
		}
	}
	if f.Name == "" {
		return &check.Error{Field: "name", Problem: "is required"}
	}
	f.Plate = strings.ToUpper(f.Plate)
	if f.ModelYear != nil && (*f.ModelYear < check.EarliestYear || *f.ModelYear > LatestModelYear) {
		return &check.Error{Field: "model_year", Problem: fmt.Sprintf("must be from %d to %d", check.EarliestYear, LatestModelYear)}
	}
	f.VIN = strings.ToUpper(strings.TrimSpace(f.VIN))
	if len(f.VIN) > MaxVIN || strings.ContainsFunc(f.VIN, func(r rune) bool { return (r < 'A' || r > 'Z') && (r < '0' || r > '9') }) {
		return &check.Error{Field: "vin", Problem: fmt.Sprintf("must be at most %d letters and digits", MaxVIN)}
	}
	if !f.DistanceUnit.Valid() {
		return &check.Error{Field: "distance_unit", Problem: "must be one of " + list(DistanceUnits())}
	}
	if !f.VolumeUnit.Valid() {
		return &check.Error{Field: "volume_unit", Problem: "must be one of " + list(VolumeUnits())}
	}
	for _, date := range []struct {
		field string
		value *civil.Date
	}{{"in_service_on", f.InServiceOn}, {"acquired_on", f.AcquiredOn}, {"retired_on", f.RetiredOn}} {
		if err := civil.Check(date.field, date.value); err != nil {
			return err
		}
	}
	if f.AcquiredOn != nil && f.RetiredOn != nil && f.RetiredOn.Before(*f.AcquiredOn) {
		return &check.Error{Field: "retired_on", Problem: "must not be before acquired_on"}
	}
	if f.AcquiredOdometer != nil {
		if err := check.Odometer("acquired_odometer", *f.AcquiredOdometer); err != nil {
			return err
		}
	}
	if err := check.Notes("notes", f.Notes); err != nil {
		return err
	}
	return check.Object("details", &f.Details)
}

// list joins units for a message, as in "mi, km".
func list[T ~string](units []T) string {
	text := make([]string, len(units))
	for i, u := range units {
		text[i] = string(u)
	}
	return strings.Join(text, ", ")
}
