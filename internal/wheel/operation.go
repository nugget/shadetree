package wheel

import (
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Operation records a group of wheels together. Create names new wheels and
// optionally installs them. Install and remove move a whole set. Mount and
// dismount change stored pairs. Replace changes tires on installed wheels.
// Only changes on a vehicle accept a reading, in the supplied unit.
type Operation struct {
	Action      string          `json:"action"`
	SetName     string          `json:"set_name,omitempty"`
	Items       []Item          `json:"items"`
	PerformedOn *pgtype.Date    `json:"performed_on,omitempty"`
	MountedOn   *pgtype.Date    `json:"mounted_on,omitempty"`
	Reading     *pgtype.Numeric `json:"reading,omitempty"`
	Unit        string          `json:"unit,omitempty"`
	Retire      bool            `json:"retire,omitempty"`
}

// Item selects one existing wheel or describes a new one. A tire name
// always creates a distinct tire. Position is the destination on install.
type Item struct {
	WheelID   *pgtype.UUID `json:"wheel_id,omitempty"`
	WheelName string       `json:"wheel_name,omitempty"`
	WheelSize *string      `json:"wheel_size,omitempty"`
	Position  string       `json:"position,omitempty"`
	TireName  string       `json:"tire_name,omitempty"`
	TireSize  *string      `json:"tire_size,omitempty"`
}

// OnVehicle reports whether this operation needs a wheel change checkpoint.
func (o Operation) OnVehicle() bool {
	return o.Action == "install" || o.Action == "remove" || o.Action == "replace" || o.Action == "create" && o.PerformedOn != nil
}

// Validate checks the operation shape before looking up the selected wheels.
// The archive checks membership, availability and dates against its calendar.
func (o Operation) Validate() error {
	if len(o.Items) == 0 {
		return validation.Error("select at least one wheel")
	}
	switch o.Action {
	case "create", "install", "remove", "replace", "mount", "dismount":
	default:
		return validation.Error("choose create, install, remove, replace, mount or dismount")
	}
	create := o.Action == "create"
	if create && strings.TrimSpace(o.SetName) == "" || !create && o.SetName != "" {
		return validation.Error("supply a nonblank set_name only for a new set")
	}
	if !validation.FiniteDates(o.PerformedOn, o.MountedOn) || (o.PerformedOn != nil) != (o.OnVehicle() || o.Action == "dismount") {
		return validation.Error("use performed_on for installation, removal, replacement or dismount")
	}
	if (o.Reading != nil) != (o.Unit != "") || o.Reading != nil && !o.OnVehicle() {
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
			if item.WheelID != nil || strings.TrimSpace(item.WheelName) == "" {
				return validation.Error("supply wheel_name for each new wheel and omit wheel_id")
			}
		} else {
			if item.WheelID == nil || !item.WheelID.Valid || wheels[*item.WheelID] || item.WheelName != "" || item.WheelSize != nil {
				return validation.Error("supply distinct wheel_id values and omit new wheel details")
			}
			wheels[*item.WheelID] = true
		}
		if o.Action == "install" || create && o.OnVehicle() {
			if !validPosition(item.Position) || positions[item.Position] {
				return validation.Error("supply distinct lowercase position names starting with a letter")
			}
			positions[item.Position] = true
		} else if item.Position != "" {
			return validation.Error("supply positions only when installing wheels")
		}
		wantTire := newPair || o.Action == "replace"
		if wantTire && strings.TrimSpace(item.TireName) == "" || !wantTire && (item.TireName != "" || item.TireSize != nil) {
			return validation.Error("supply tire_name for each new tire and omit tire details otherwise")
		}
	}
	return nil
}
