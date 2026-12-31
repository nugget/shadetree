package wheel

import (
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Operation records a group of wheels together. Create populates an empty
// set or names a new set and optionally installs it. Install accepts
// explicit items or a WheelSetID to reuse last or preferred positions.
// Remove takes all wheels off the vehicle. Mount and dismount change stored
// pairs. Replace changes tires on either fitted or stored wheels.
// Only changes on a vehicle accept a reading, in the supplied unit.
type Operation struct {
	Action         string          `json:"action"`
	SetName        string          `json:"set_name,omitempty"`
	Items          []Item          `json:"items,omitempty"`
	PerformedOn    *pgtype.Date    `json:"performed_on,omitempty"`
	MountedOn      *pgtype.Date    `json:"mounted_on,omitempty"`
	Reading        *pgtype.Numeric `json:"reading,omitempty"`
	Unit           string          `json:"unit,omitempty"`
	Retire         bool            `json:"retire,omitempty"`
	WheelSetID     *pgtype.UUID    `json:"wheel_set_id,omitempty"`
	SetDescription *string         `json:"set_description,omitempty"`
	AcquiredOn     *pgtype.Date    `json:"acquired_on,omitempty"`
}

// Item selects one existing wheel or describes a new one. A tire name
// always creates a distinct tire. Position is the destination on install
// and the optional preferred position when creating a wheel in storage.
type Item struct {
	WheelID                *pgtype.UUID    `json:"wheel_id,omitempty"`
	WheelName              string          `json:"wheel_name,omitempty"`
	WheelSize              *string         `json:"wheel_size,omitempty"`
	Position               string          `json:"position,omitempty"`
	TireName               string          `json:"tire_name,omitempty"`
	TireSize               *string         `json:"tire_size,omitempty"`
	DiameterIn             *pgtype.Numeric `json:"diameter_in,omitempty"`
	WidthIn                *pgtype.Numeric `json:"width_in,omitempty"`
	OffsetMM               *pgtype.Numeric `json:"offset_mm,omitempty"`
	StartingDistance       *pgtype.Numeric `json:"starting_distance,omitempty"`
	StartingDistanceUnit   *string         `json:"starting_distance_unit,omitempty"`
	StartingDistanceSource *string         `json:"starting_distance_source,omitempty"`
}

// Wheel describes a newly created rim before assigning it to its set.
func (i Item) Wheel() Wheel {
	w := Wheel{Name: i.WheelName, SizeDesignation: i.WheelSize, DiameterIn: i.DiameterIn, WidthIn: i.WidthIn, OffsetMM: i.OffsetMM}
	if i.Position != "" {
		w.PreferredPosition = &i.Position
	}
	return w
}

// Tire describes the new tire, including any documented use before mounting.
func (i Item) Tire() Tire {
	return Tire{Name: i.TireName, SizeDesignation: i.TireSize, StartingDistance: i.StartingDistance,
		StartingDistanceUnit: i.StartingDistanceUnit, StartingDistanceSource: i.StartingDistanceSource}
}

// MayChangeVehicle reports whether the operation can need a checkpoint.
// A replacement only needs one if its wheels are currently fitted.
func (o Operation) MayChangeVehicle() bool {
	return o.Action == "install" || o.Action == "remove" || o.Action == "replace" || o.Action == "create" && o.PerformedOn != nil
}

// Validate checks the operation shape before looking up the selected wheels.
// The archive checks membership, availability and dates against its calendar.
func (o Operation) Validate() error {
	switch o.Action {
	case "create", "install", "remove", "replace", "mount", "dismount":
	default:
		return validation.Error("choose create, install, remove, replace, mount or dismount")
	}
	create := o.Action == "create"
	if o.WheelSetID != nil && (!o.WheelSetID.Valid || !create && o.Action != "install") {
		return validation.Error("use wheel_set_id only to create wheels or install a set")
	}
	if o.Action == "install" && o.WheelSetID != nil {
		if o.Items != nil {
			return validation.Error("omit items when installing by wheel_set_id")
		}
	} else if len(o.Items) == 0 {
		return validation.Error("select at least one wheel")
	}
	if create {
		if (o.WheelSetID == nil || o.SetName != "") && strings.TrimSpace(o.SetName) == "" {
			return validation.Error("supply a nonblank set_name for a new set")
		}
	} else if o.SetName != "" || o.SetDescription != nil || o.AcquiredOn != nil {
		return validation.Error("supply set details only when creating wheels")
	}
	if !validation.FiniteDates(o.PerformedOn, o.MountedOn, o.AcquiredOn) {
		return validation.Error("performed_on, mounted_on and acquired_on must be finite dates")
	}
	if (o.PerformedOn != nil) != (o.MayChangeVehicle() || o.Action == "dismount") {
		return validation.Error("use performed_on for installation, removal, replacement or dismount")
	}
	if (o.Reading != nil) != (o.Unit != "") || o.Reading != nil && !o.MayChangeVehicle() {
		return validation.Error("supply reading and unit together only for changes on the vehicle")
	}
	if o.Retire && o.Action != "replace" && o.Action != "dismount" {
		return validation.Error("only retire tires when replacing or dismounting them")
	}
	newPair := o.Action == "mount" || create && o.Items[0].TireName != ""
	if o.MountedOn != nil && !newPair {
		return validation.Error("use mounted_on only for new mountings")
	}
	wheels := map[pgtype.UUID]bool{}
	positions := map[string]bool{}
	for _, item := range o.Items {
		if create {
			if item.WheelID != nil {
				return validation.Error("omit wheel_id when creating wheels")
			}
			if err := item.Wheel().Validate(); err != nil {
				return err
			}
		} else {
			if item.WheelID == nil || !item.WheelID.Valid || wheels[*item.WheelID] || item.WheelName != "" || item.WheelSize != nil ||
				item.DiameterIn != nil || item.WidthIn != nil || item.OffsetMM != nil {
				return validation.Error("supply distinct wheel_id values and omit new wheel details")
			}
			wheels[*item.WheelID] = true
		}
		if o.Action == "install" || create && (o.PerformedOn != nil || item.Position != "") {
			if !validPosition(item.Position) || positions[item.Position] {
				return validation.Error("supply distinct lowercase position names starting with a letter")
			}
			positions[item.Position] = true
		} else if item.Position != "" {
			return validation.Error("supply positions only when creating or installing wheels")
		}
		if newPair || o.Action == "replace" {
			if err := item.Tire().Validate(); err != nil {
				return err
			}
		} else if item.Tire() != (Tire{}) {
			return validation.Error("omit tire details unless creating tires")
		}
	}
	return nil
}
