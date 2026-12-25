// Package vehicle describes a vehicle's profile, odometer observations
// and registration history. PostgreSQL assigns IDs and maintains attribution separately.
package vehicle

import (
	"encoding/hex"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Summary identifies a vehicle in the fleet list. It deliberately omits
// private identifiers, ownership details and free-form notes. Nil fields
// are unknown. Use ID to distinguish vehicles with the same display name.
// ThumbnailMediaID identifies the downloadable original for the selected
// attachment. Both IDs disappear if the link or original is withdrawn.
// DisplayColor is the optional chart color from [Vehicle].
type Summary struct {
	ID           pgtype.UUID `json:"id"`
	DisplayName  string      `json:"display_name"`
	VehicleType  *string     `json:"vehicle_type,omitempty"`
	Make         *string     `json:"make,omitempty"`
	Model        *string     `json:"model,omitempty"`
	Trim         *string     `json:"trim,omitempty"`
	ModelYear    *int16      `json:"model_year,omitempty"`
	OdometerUnit *string     `json:"odometer_unit,omitempty"`

	DisplayColor          *string      `json:"display_color,omitempty"`
	ThumbnailAttachmentID *pgtype.UUID `json:"thumbnail_attachment_id,omitempty"`
	ThumbnailMediaID      *pgtype.UUID `json:"thumbnail_media_id,omitempty"`
}

// Vehicle holds the writable profile of a physical vehicle. Only DisplayName
// is required. Nil fields are unknown. FirstInServiceOn can predate ownership.
// RetiredOn is the first day outside the active fleet. History remains available.
//
// OdometerInID and OdometerOutID identify specific [OdometerReading] records
// at acquisition and retirement. Neither is inferred from the reading dates.
// OdometerUnit suggests mi or km for future entries.
//
// DisplayColor is an opaque sRGB #rrggbb value for charts and icons,
// independent of paint. Writes accept either case and reads use lowercase.
// ThumbnailAttachmentID selects an image attached directly to this
// vehicle after creation. Clients choose the icon shape.
type Vehicle struct {
	DisplayName        string       `json:"display_name"`
	VehicleType        *string      `json:"vehicle_type,omitempty"`
	Make               *string      `json:"make,omitempty"`
	Model              *string      `json:"model,omitempty"`
	Trim               *string      `json:"trim,omitempty"`
	ModelYear          *int16       `json:"model_year,omitempty"`
	VIN                *string      `json:"vin,omitempty"`
	ManufacturerSerial *string      `json:"manufacturer_serial,omitempty"`
	FirstInServiceOn   *pgtype.Date `json:"first_in_service_on,omitempty"`
	Notes              string       `json:"notes,omitempty"`
	AcquiredOn         *pgtype.Date `json:"acquired_on,omitempty"`
	OdometerInID       *pgtype.UUID `json:"odometer_in_id,omitempty"`
	RetiredOn          *pgtype.Date `json:"retired_on,omitempty"`
	OdometerOutID      *pgtype.UUID `json:"odometer_out_id,omitempty"`
	Plate              *string      `json:"plate,omitempty"`
	OdometerUnit       *string      `json:"odometer_unit,omitempty"`

	DisplayColor          *string      `json:"display_color,omitempty"`
	ThumbnailAttachmentID *pgtype.UUID `json:"thumbnail_attachment_id,omitempty"`
}

// Validate checks profile fields, including the six hexadecimal digits of
// a display color. The store checks the records behind the links.
func (v Vehicle) Validate() error {
	if strings.TrimSpace(v.DisplayName) == "" {
		return validation.Error("vehicle needs a display name")
	}
	if v.OdometerUnit != nil && !validUnit(*v.OdometerUnit) {
		return validation.Error("expected odometer unit must be mi or km")
	}
	if v.DisplayColor != nil {
		const invalid = validation.Error("display color must be #RRGGBB")
		color := *v.DisplayColor
		if len(color) != 7 || color[0] != '#' {
			return invalid
		}
		if _, err := hex.DecodeString(color[1:]); err != nil {
			return invalid
		}
	}
	if v.ThumbnailAttachmentID != nil && !v.ThumbnailAttachmentID.Valid {
		return validation.Error("invalid thumbnail attachment ID")
	}
	if !validation.FiniteDates(v.FirstInServiceOn, v.AcquiredOn, v.RetiredOn) {
		return validation.Error("first_in_service_on, acquired_on and retired_on must be finite calendar dates")
	}
	if v.AcquiredOn != nil && v.RetiredOn != nil &&
		v.RetiredOn.Time.Format(time.DateOnly) < v.AcquiredOn.Time.Format(time.DateOnly) {
		return validation.Error("retired_on precedes acquired_on")
	}
	if (v.OdometerInID != nil && !v.OdometerInID.Valid) || (v.OdometerOutID != nil && !v.OdometerOutID.Valid) {
		return validation.Error("invalid odometer checkpoint ID")
	}
	return nil
}

// OdometerReading records one observation in the unit displayed by the meter.
// ObservedOn is the local calendar day. Leave ObservedAt nil if the instant
// is unknown. TimeZone preserves the source IANA name or UTC offset when known.
// Use the timestamp offset for the local day when TimeZone is nil.
// Two observations may have the same day, value and unit. Origin is
// observed for a direct reading, reported for a value from another source,
// synthetic for a reconstruction, or nil when unknown. Synthetic values
// cannot establish the current meter or fuel, service or tire mileage.
type OdometerReading struct {
	VehicleID  pgtype.UUID    `json:"vehicle_id"`
	ObservedOn pgtype.Date    `json:"observed_on"`
	Reading    pgtype.Numeric `json:"reading"`
	Unit       string         `json:"unit"`
	ObservedAt *time.Time     `json:"observed_at,omitempty"`
	TimeZone   *string        `json:"time_zone,omitempty"`
	Origin     *string        `json:"origin,omitempty"`
}

// Validate requires a vehicle, local day and nonnegative reading in mi or km.
// Zero is a reading. Reject precision PostgreSQL would round or truncate.
func (r OdometerReading) Validate() error {
	if err := r.ValidateFields(); err != nil {
		return err
	}
	return validation.ObservationTime(r.ObservedOn, r.ObservedAt, r.TimeZone)
}

// ValidateFields checks the vehicle, day, reading and unit before encoding
// a retry receipt. Use [OdometerReading.Validate] to check the clock too.
func (r OdometerReading) ValidateFields() error {
	if !r.VehicleID.Valid || !validation.FiniteDates(&r.ObservedOn) {
		return validation.Error("supply vehicle_id and a finite observed_on")
	}
	if r.Origin != nil && *r.Origin != "observed" && *r.Origin != "reported" && *r.Origin != "synthetic" {
		return validation.Error("odometer origin must be observed, reported or synthetic")
	}
	if !validUnit(r.Unit) {
		return validation.Error("odometer reading unit must be mi or km")
	}
	n := r.Reading
	if !n.Valid || n.NaN || n.InfinityModifier != pgtype.Finite || n.Int == nil || n.Int.Sign() < 0 {
		return validation.Error("odometer reading must be finite and nonnegative")
	}
	// numeric(14,4) has ten whole digits. Count them without converting to float.
	if n.Exp < -4 || int64(len(n.Int.String()))+int64(n.Exp) > 10 {
		return validation.Error("odometer reading exceeds ten whole or four fractional digits")
	}
	return nil
}

func validUnit(unit string) bool {
	return unit == "mi" || unit == "km"
}

// Reassignment identifies the destination vehicle for a history record.
// Vehicle-specific links can block a move.
type Reassignment struct {
	VehicleID pgtype.UUID `json:"vehicle_id"`
}
