// Package fuel describes fuel purchases in the units and currency of the
// original transaction. A vehicle's odometer unit is independent of the pump.
package fuel

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// Fill holds the writable fields of a fuel purchase. FilledOn is the local
// calendar day. Keep FilledAt nil for date-only evidence. TimeZone records
// the source IANA name or UTC offset when known. If omitted, the timestamp
// offset determines the local day.
//
// VolumeUnit is L, gal_us or gal_imperial. Cost is the total in major units
// of Currency. Leave cost or currency nil when unknown. Unit price is derived
// on read. Volume and cost accept up to four fractional digits.
//
// Supply latitude and longitude together in WGS 84 degrees. The accuracy
// radius and elevation use meters. Temperature uses degrees Celsius.
//
// A fill is full by default. Partial means the tank was left partly full.
// FuelEconomyReset discards the previous baseline before this fill, even
// if this fill is partial. Neither flag implies the other.
//
// Station and Brand describe the visit. A payment wallet does not establish
// card presence. Leave CardPresent nil when unknown or inapplicable.
type Fill struct {
	VehicleID         pgtype.UUID     `json:"vehicle_id"`
	OdometerReadingID *pgtype.UUID    `json:"odometer_reading_id,omitempty"`
	FilledOn          pgtype.Date     `json:"filled_on"`
	FilledAt          *time.Time      `json:"filled_at,omitempty"`
	TimeZone          *string         `json:"time_zone,omitempty"`
	Volume            pgtype.Numeric  `json:"volume"`
	VolumeUnit        string          `json:"volume_unit"`
	Cost              *pgtype.Numeric `json:"cost,omitempty"`
	Currency          *string         `json:"currency,omitempty"`
	Partial           bool            `json:"partial"`
	FuelEconomyReset  bool            `json:"fuel_economy_reset"`
	FuelGrade         *string         `json:"fuel_grade,omitempty"`
	Station           *string         `json:"station,omitempty"`
	Brand             *string         `json:"brand,omitempty"`
	Latitude          *pgtype.Numeric `json:"latitude,omitempty"`
	Longitude         *pgtype.Numeric `json:"longitude,omitempty"`
	LocationAccuracyM *pgtype.Numeric `json:"location_accuracy_m,omitempty"`
	LocationSource    *string         `json:"location_source,omitempty"`
	TemperatureC      *pgtype.Numeric `json:"temperature_c,omitempty"`
	ElevationM        *pgtype.Numeric `json:"elevation_m,omitempty"`
	PaymentSource     *string         `json:"payment_source,omitempty"`
	PaymentWallet     *string         `json:"payment_wallet,omitempty"`
	CardPresent       *bool           `json:"card_present,omitempty"`
	Notes             string          `json:"notes,omitempty"`
}

// Validate requires a vehicle, a local day and a positive volume. It rejects
// values that would lose precision, unrecognized ISO 4217 codes and incomplete
// coordinate pairs. An instant must agree with the local day in the source
// zone. PostgreSQL checks ownership and reuse of the reading.
func (f Fill) Validate() error {
	if err := f.ValidateFields(); err != nil {
		return err
	}
	return validation.ObservationTime(f.FilledOn, f.FilledAt, f.TimeZone)
}

// ValidateFields checks all fields except the optional clock and source
// zone. Check numeric bounds before encoding a retry receipt. Use [Fill.Validate]
// for a full check when no previous receipt can apply.
func (f Fill) ValidateFields() error {
	if !f.VehicleID.Valid || !validation.FiniteDates(&f.FilledOn) {
		return validation.Error("supply vehicle_id and a finite filled_on")
	}
	if f.OdometerReadingID != nil && !f.OdometerReadingID.Valid {
		return validation.Error("invalid odometer reading ID")
	}
	if f.VolumeUnit != "L" && f.VolumeUnit != "gal_us" && f.VolumeUnit != "gal_imperial" {
		return validation.Error("volume unit must be L, gal_us or gal_imperial")
	}
	if !validation.FitsDecimal(f.Volume, 9, 4) || f.Volume.Int.Sign() <= 0 {
		return validation.Error("volume must be positive with at most 5 whole digits and 4 decimal places")
	}
	if err := validation.Cost(f.Cost, f.Currency); err != nil {
		return err
	}
	if f.TemperatureC != nil && !validation.FitsDecimal(*f.TemperatureC, 5, 2) {
		return validation.Error("temperature_c allows at most 3 whole digits and 2 decimal places")
	}
	if f.ElevationM != nil && !validation.FitsDecimal(*f.ElevationM, 8, 2) {
		return validation.Error("elevation_m allows at most 6 whole digits and 2 decimal places")
	}
	return f.validateLocation()
}

func (f Fill) validateLocation() error {
	if f.Latitude == nil && f.Longitude == nil && f.LocationAccuracyM == nil && f.LocationSource == nil {
		return nil
	}
	if f.Latitude == nil || f.Longitude == nil {
		return validation.Error("fill location needs both latitude and longitude")
	}
	if !coordinate(*f.Latitude, 90) || !coordinate(*f.Longitude, 180) {
		return validation.Error("invalid fill coordinates or more than six decimal places")
	}
	if a := f.LocationAccuracyM; a != nil && (!validation.FitsDecimal(*a, 8, 2) || a.Int.Sign() < 0) {
		return validation.Error("location_accuracy_m must be nonnegative with at most 6 whole digits and 2 decimal places")
	}
	return nil
}

func coordinate(n pgtype.Numeric, limit int64) bool {
	if !validation.FitsDecimal(n, 9, 6) {
		return false
	}
	// At most nine digits, including the six fractional places.
	microdegrees := n.Int.Int64()
	for exp := n.Exp; exp > -6; exp-- {
		microdegrees *= 10
	}
	return microdegrees >= -limit*1_000_000 && microdegrees <= limit*1_000_000
}

// Purchase creates a [Fill] and optionally records the meter at the pump.
// Supply either Odometer or the fill's existing OdometerReadingID, or omit
// both. Readings taken at a different time should be recorded independently.
type Purchase struct {
	Fill
	Odometer *Meter `json:"odometer,omitempty"`
}

// Meter is a new reading in mi or km. It shares the vehicle, local day,
// optional instant and source zone of the purchase. Origin can be observed
// or reported. Leave it nil if unknown. A fill cannot use a synthetic value.
type Meter struct {
	Reading pgtype.Numeric `json:"reading"`
	Unit    string         `json:"unit"`
	Origin  *string        `json:"origin,omitempty"`
}

// Replacement edits a fill alone by default. To correct its existing
// reading too, keep the link and include the complete reading and its
// quoted ETag. The two observations can have different dates and times.
type Replacement struct {
	Fill
	OdometerReading     *vehicle.OdometerReading `json:"odometer_reading,omitempty"`
	OdometerReadingETag *string                  `json:"odometer_reading_etag,omitempty"`
}

// Reassignment corrects the vehicle on a purchase. If the fill links to a
// reading, supply its entire quoted ETag to move both records together.
// Otherwise leave OdometerReadingETag nil.
type Reassignment struct {
	VehicleID           pgtype.UUID `json:"vehicle_id"`
	OdometerReadingETag *string     `json:"odometer_reading_etag,omitempty"`
}
