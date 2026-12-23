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
// identifies the usual vehicle. Actual use follows installations.
type Set struct {
	VehicleID *pgtype.UUID `json:"vehicle_id,omitempty"`
	Name      string       `json:"name"`
	Notes     string       `json:"notes,omitempty"`
}

// Wheel identifies one rim. SizeDesignation is the marked size. Group
// membership describes the current set and can change independently of use.
type Wheel struct {
	WheelSetID      *pgtype.UUID `json:"wheel_set_id,omitempty"`
	Name            string       `json:"name"`
	Make            *string      `json:"make,omitempty"`
	Model           *string      `json:"model,omitempty"`
	SizeDesignation *string      `json:"size_designation,omitempty"`
	SerialNumber    *string      `json:"serial_number,omitempty"`
	RetiredOn       *pgtype.Date `json:"retired_on,omitempty"`
	Notes           string       `json:"notes,omitempty"`
}

// Tire identifies one physical tire. Replacements get new IDs even when
// they have identical sizes and tire identification numbers.
type Tire struct {
	Name            string       `json:"name"`
	Make            *string      `json:"make,omitempty"`
	Model           *string      `json:"model,omitempty"`
	SizeDesignation *string      `json:"size_designation,omitempty"`
	TIN             *string      `json:"tin,omitempty"`
	RetiredOn       *pgtype.Date `json:"retired_on,omitempty"`
	Notes           string       `json:"notes,omitempty"`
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
	if retired != nil && !finite(*retired) {
		return validation.Error("retired_on must be a finite date")
	}
	return nil
}

func finite(day pgtype.Date) bool { return day.Valid && day.InfinityModifier == pgtype.Finite }

// Validate requires a name even for a set without an assigned vehicle.
func (s Set) Validate() error { return validateItem(s.Name, nil) }

// Validate checks the wheel label and optional retirement day.
func (w Wheel) Validate() error { return validateItem(w.Name, w.RetiredOn) }

// Validate checks the tire label and optional retirement day.
func (t Tire) Validate() error { return validateItem(t.Name, t.RetiredOn) }

// Validate accepts a same-day dismount and checks both physical IDs.
func (m Mounting) Validate() error {
	if !m.WheelID.Valid || !m.TireID.Valid {
		return validation.Error("a mounting needs wheel_id and tire_id")
	}
	if m.MountedOn != nil && !finite(*m.MountedOn) || m.DismountedOn != nil && !finite(*m.DismountedOn) {
		return validation.Error("use finite mounting dates")
	}
	if m.MountedOn != nil && m.DismountedOn != nil && m.MountedOn.Time.Format(time.DateOnly) > m.DismountedOn.Time.Format(time.DateOnly) {
		return validation.Error("dismount precedes mounting")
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

// Validate checks the local time, service link and distinct positions
// and wheels. Position names use lowercase identifiers such as left_front
// or right_rear_outer to accommodate vehicles with more than four wheels.
func (c Change) Validate() error {
	if !c.VehicleID.Valid || !finite(c.PerformedOn) {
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
		if p.Position == "" || p.Position[0] < 'a' || p.Position[0] > 'z' || strings.Trim(p.Position, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" || positions[p.Position] {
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

// Mileage totals only measured periods, rounded once to four places.
// Nil totals indicate no supported distances. Incomplete also flags a
// partial total when another installation lacks a usable endpoint.
type Mileage struct {
	TireID     pgtype.UUID     `json:"tire_id"`
	KnownMiles *pgtype.Numeric `json:"known_miles,omitempty"`
	KnownKM    *pgtype.Numeric `json:"known_km,omitempty"`
	Incomplete bool            `json:"incomplete"`
	Installed  bool            `json:"installed"`
}
