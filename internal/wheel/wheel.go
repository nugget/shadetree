// Package wheel tracks physical wheels and tires through mounting,
// storage, rotations and changes on a vehicle.
package wheel

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Set names a group such as street, rain or track. VehicleID optionally
// identifies the usual vehicle. Description distinguishes similar sets.
// DisposedOn ends ownership. Record the reason in Disposition when known.
type Set struct {
	VehicleID   *pgtype.UUID `json:"vehicle_id,omitempty"`
	Name        string       `json:"name"`
	Notes       string       `json:"notes,omitempty"`
	Description *string      `json:"description,omitempty"`
	AcquiredOn  *pgtype.Date `json:"acquired_on,omitempty"`
	DisposedOn  *pgtype.Date `json:"disposed_on,omitempty"`
	Disposition *string      `json:"disposition,omitempty"`
}

// Wheel identifies one rim. SizeDesignation is the marked size. Group
// membership describes the current set and can change independently of use.
// Diameter and width are in inches. Offset is signed in millimeters (ET).
// PreferredPosition suggests a layout before the first recorded installation.
type Wheel struct {
	WheelSetID        *pgtype.UUID    `json:"wheel_set_id,omitempty"`
	Name              string          `json:"name"`
	Make              *string         `json:"make,omitempty"`
	Model             *string         `json:"model,omitempty"`
	SizeDesignation   *string         `json:"size_designation,omitempty"`
	SerialNumber      *string         `json:"serial_number,omitempty"`
	RetiredOn         *pgtype.Date    `json:"retired_on,omitempty"`
	Notes             string          `json:"notes,omitempty"`
	DiameterIn        *pgtype.Numeric `json:"diameter_in,omitempty"`
	WidthIn           *pgtype.Numeric `json:"width_in,omitempty"`
	OffsetMM          *pgtype.Numeric `json:"offset_mm,omitempty"`
	PreferredPosition *string         `json:"preferred_position,omitempty"`
}

// Tire identifies one physical tire. Replacements get new IDs even when
// they have identical sizes and tire identification numbers. StartingDistance
// covers only use before the first recorded installation. Supply its original
// unit and source, or omit all three fields when prior use is unknown.
type Tire struct {
	Name                   string          `json:"name"`
	Make                   *string         `json:"make,omitempty"`
	Model                  *string         `json:"model,omitempty"`
	SizeDesignation        *string         `json:"size_designation,omitempty"`
	TIN                    *string         `json:"tin,omitempty"`
	RetiredOn              *pgtype.Date    `json:"retired_on,omitempty"`
	Notes                  string          `json:"notes,omitempty"`
	StartingDistance       *pgtype.Numeric `json:"starting_distance,omitempty"`
	StartingDistanceUnit   *string         `json:"starting_distance_unit,omitempty"`
	StartingDistanceSource *string         `json:"starting_distance_source,omitempty"`
}

// Mounting pairs a tire with a wheel, including time in storage. A nil
// MountedOn means the day is unknown. Leave DismountedOn nil until the
// tire comes off the rim. WorkRecordServiceID optionally links the
// performed service that fitted the tire.
type Mounting struct {
	WheelID             pgtype.UUID  `json:"wheel_id"`
	TireID              pgtype.UUID  `json:"tire_id"`
	WorkRecordServiceID *pgtype.UUID `json:"work_record_service_id,omitempty"`
	MountedOn           *pgtype.Date `json:"mounted_on,omitempty"`
	DismountedOn        *pgtype.Date `json:"dismounted_on,omitempty"`
	Notes               string       `json:"notes,omitempty"`
}

func validateItem(name string, retired *pgtype.Date) error {
	if strings.TrimSpace(name) == "" {
		return validation.Error("supply a nonblank name")
	}
	if !validation.FiniteDates(retired) {
		return validation.Error("retired_on must be a finite date")
	}
	return nil
}

// Validate checks the name and any recorded ownership dates.
func (s Set) Validate() error {
	if !validation.FiniteDates(s.AcquiredOn, s.DisposedOn) {
		return validation.Error("acquired_on and disposed_on must be finite dates")
	}
	if s.AcquiredOn != nil && s.DisposedOn != nil && s.DisposedOn.Time.Format(time.DateOnly) < s.AcquiredOn.Time.Format(time.DateOnly) {
		return validation.Error("disposed_on precedes acquired_on")
	}
	if s.Disposition != nil && (s.DisposedOn == nil || strings.TrimSpace(*s.Disposition) == "") {
		return validation.Error("a disposition needs a nonblank reason and disposed_on")
	}
	return validateItem(s.Name, nil)
}

// Validate accepts independently known dimensions and a zero or negative offset.
func (w Wheel) Validate() error {
	for _, size := range []*pgtype.Numeric{w.DiameterIn, w.WidthIn} {
		if size != nil && (!validation.FitsDecimal(*size, 8, 4) || size.Int.Sign() <= 0) {
			return validation.Error("diameter_in and width_in must be positive with at most four whole and four fractional digits")
		}
	}
	if w.OffsetMM != nil && !validation.FitsDecimal(*w.OffsetMM, 8, 4) {
		return validation.Error("offset_mm must have at most four whole and four fractional digits")
	}
	if w.PreferredPosition != nil && !validPosition(*w.PreferredPosition) {
		return validation.Error("use a lowercase position name starting with a letter for preferred_position")
	}
	return validateItem(w.Name, w.RetiredOn)
}

// Validate checks the tire label, retirement day and any prior use. A
// documented zero is valid. Distances in mi or km allow four decimal places.
func (t Tire) Validate() error {
	if err := validateItem(t.Name, t.RetiredOn); err != nil {
		return err
	}
	d, unit, source := t.StartingDistance, t.StartingDistanceUnit, t.StartingDistanceSource
	if d == nil && unit == nil && source == nil {
		return nil
	}
	if d == nil || unit == nil || source == nil || strings.TrimSpace(*source) == "" {
		return validation.Error("supply starting_distance, starting_distance_unit and a nonblank starting_distance_source together")
	}
	if *unit != "mi" && *unit != "km" {
		return validation.Error("starting_distance_unit must be mi or km")
	}
	if !validation.FitsDecimal(*d, 14, 4) || d.Int.Sign() < 0 {
		return validation.Error("starting_distance must be nonnegative with at most 10 whole digits and 4 decimal places")
	}
	return nil
}

// Validate accepts a same-day dismount and checks both physical IDs.
func (m Mounting) Validate() error {
	if !m.WheelID.Valid || !m.TireID.Valid {
		return validation.Error("a mounting needs wheel_id and tire_id")
	}
	if !validation.FiniteDates(m.MountedOn, m.DismountedOn) {
		return validation.Error("mounted_on and dismounted_on must be finite calendar dates")
	}
	if m.MountedOn != nil && m.DismountedOn != nil && m.MountedOn.Time.Format(time.DateOnly) > m.DismountedOn.Time.Format(time.DateOnly) {
		return validation.Error("dismounted_on precedes mounted_on")
	}
	return nil
}

// Checkpoint supplies the local day and optional shared odometer reading
// for one change. Include both work and service IDs to link an existing
// performance. WheelSetID describes the selected incoming set.
type Checkpoint struct {
	VehicleID         pgtype.UUID  `json:"vehicle_id"`
	WorkRecordID      *pgtype.UUID `json:"work_record_id,omitempty"`
	ServiceID         *pgtype.UUID `json:"service_id,omitempty"`
	WheelSetID        *pgtype.UUID `json:"wheel_set_id,omitempty"`
	PerformedOn       pgtype.Date  `json:"performed_on"`
	PerformedAt       *time.Time   `json:"performed_at,omitempty"`
	TimeZone          *string      `json:"time_zone,omitempty"`
	OdometerReadingID *pgtype.UUID `json:"odometer_reading_id,omitempty"`
	Notes             string       `json:"notes,omitempty"`
}

// Fitment describes one affected position after the change. Set Remove
// to leave it empty. Supply the wheel and, when known, its mounting to
// install an assembly. A tire ID alone cannot identify a mounting.
type Fitment struct {
	Position       string       `json:"position"`
	WheelID        *pgtype.UUID `json:"wheel_id,omitempty"`
	TireMountingID *pgtype.UUID `json:"tire_mounting_id,omitempty"`
	Remove         bool         `json:"remove,omitempty"`
}

// Change replaces the listed positions together. Omitted positions stay
// on the vehicle. Include both sides of a rotation in the same request.
type Change struct {
	Checkpoint
	Positions []Fitment `json:"positions"`
}

func validPosition(name string) bool {
	return name != "" && name[0] >= 'a' && name[0] <= 'z' && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789_") == ""
}

// Validate checks the local time, service link and distinct positions
// and wheels. Position names use lowercase identifiers such as left_front
// or right_rear_outer to accommodate vehicles with more than four wheels.
func (c Change) Validate() error {
	if !c.VehicleID.Valid || !validation.FiniteDates(&c.PerformedOn) {
		return validation.Error("supply vehicle_id and a finite performed_on")
	}
	if err := validation.ObservationTime(c.PerformedOn, c.PerformedAt, c.TimeZone); err != nil {
		return err
	}
	if (c.WorkRecordID == nil) != (c.ServiceID == nil) {
		return validation.Error("supply work_record_id and service_id together")
	}
	if len(c.Positions) == 0 {
		return validation.Error("list at least one changed position")
	}
	positions := map[string]bool{}
	wheels := map[pgtype.UUID]bool{}
	for _, p := range c.Positions {
		if !validPosition(p.Position) || positions[p.Position] {
			return validation.Error("use distinct lowercase position names starting with a letter, followed by letters, digits or underscores")
		}
		positions[p.Position] = true
		if p.Remove {
			if p.WheelID != nil || p.TireMountingID != nil {
				return validation.Error("omit wheel and mounting IDs for removal")
			}
			continue
		}
		if p.WheelID == nil || !p.WheelID.Valid || wheels[*p.WheelID] {
			return validation.Error("supply a distinct wheel_id for each installation")
		}
		wheels[*p.WheelID] = true
	}
	return nil
}

// Installation records one continuous period on the car. Only a change
// can start or end a period. Nil RemovedChangeID means still installed.
type Installation struct {
	VehicleID         pgtype.UUID  `json:"vehicle_id"`
	Position          string       `json:"position"`
	WheelID           pgtype.UUID  `json:"wheel_id"`
	TireMountingID    *pgtype.UUID `json:"tire_mounting_id,omitempty"`
	InstalledChangeID pgtype.UUID  `json:"installed_change_id"`
	RemovedChangeID   *pgtype.UUID `json:"removed_change_id,omitempty"`
}

// Mileage adds a tire's documented starting distance once to its measured
// installations and rounds the total to four places. Incomplete flags a
// missing installation distance or a tire with no distance evidence at all.
// Only the latter has nil totals. Installed reports an open installation.
type Mileage struct {
	TireID     pgtype.UUID     `json:"tire_id"`
	KnownMiles *pgtype.Numeric `json:"known_miles,omitempty"`
	KnownKM    *pgtype.Numeric `json:"known_km,omitempty"`
	Incomplete bool            `json:"incomplete"`
	Installed  bool            `json:"installed"`
}
