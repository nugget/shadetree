package api

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/wheel"
)

func TestOpenAPIDisposition(t *testing.T) {
	t.Parallel()
	schemas := readReference(t).Components.Schemas
	for _, name := range []string{"WheelSet", "WheelSetInput", "WheelSetEntry", "SquawkDecision", "SquawkDetail", "SquawkEntry"} {
		fields := schemas[name].Properties
		_, hasDate := fields["disposed_on"]
		description := fields["disposition"].Description
		if description == "" || strings.Contains(description, "disposed_on") != hasDate {
			t.Errorf("%s.disposition description %q does not match the schema", name, description)
		}
	}
}

func addWheelSchemas(t *testing.T, schemas map[string]any) {
	t.Helper()
	schemas["WheelOperation"] = objectSchema(t, requestSchema, reflect.TypeFor[wheel.Operation]())
	schemas["WheelItem"] = objectSchema(t, requestSchema, reflect.TypeFor[wheel.Item]())
	for name, typ := range map[string]reflect.Type{
		"WheelSet":     reflect.TypeFor[wheel.Set](),
		"Wheel":        reflect.TypeFor[wheel.Wheel](),
		"Tire":         reflect.TypeFor[wheel.Tire](),
		"TireMounting": reflect.TypeFor[wheel.Mounting](),
		"WheelChange":  reflect.TypeFor[wheel.Change](),
		"Fitment":      reflect.TypeFor[wheel.Fitment](),
	} {
		schemas[name] = objectSchema(t, responseSchema, typ)
		schemas[name+"Input"] = objectSchema(t, requestSchema, typ)
	}
	for name, typ := range map[string]reflect.Type{
		"WheelEquipment":      reflect.TypeFor[store.WheelEquipment](),
		"EquippedSet":         reflect.TypeFor[store.EquippedSet](),
		"EquippedWheel":       reflect.TypeFor[store.EquippedWheel](),
		"WheelSetEntry":       reflect.TypeFor[store.SetEntry](),
		"WheelEntry":          reflect.TypeFor[store.WheelEntry](),
		"TireEntry":           reflect.TypeFor[store.TireEntry](),
		"TireMountingEntry":   reflect.TypeFor[store.MountingEntry](),
		"WheelChangeEntry":    reflect.TypeFor[store.ChangeEntry](),
		"InstallationEntry":   reflect.TypeFor[store.InstallationEntry](),
		"TireMileage":         reflect.TypeFor[wheel.Mileage](),
		"WheelSets":           reflect.TypeFor[wheelSetsResponse](),
		"Wheels":              reflect.TypeFor[wheelsResponse](),
		"Tires":               reflect.TypeFor[tiresResponse](),
		"TireMountings":       reflect.TypeFor[mountingsResponse](),
		"MountingHistory":     reflect.TypeFor[mountingHistoryResponse](),
		"WheelChangeHistory":  reflect.TypeFor[wheelChangesResponse](),
		"InstallationHistory": reflect.TypeFor[installationsResponse](),
		"TireMileageList":     reflect.TypeFor[tireMileageResponse](),
	} {
		schemas[name] = objectSchema(t, responseSchema, typ)
	}
}

func wheelListSchema(t *testing.T, typ reflect.Type) map[string]any {
	t.Helper()
	name := map[reflect.Type]string{
		reflect.TypeFor[[]wheel.Item]():              "WheelItem",
		reflect.TypeFor[[]store.EquippedWheel]():     "EquippedWheel",
		reflect.TypeFor[[]store.EquippedSet]():       "EquippedSet",
		reflect.TypeFor[[]store.SetEntry]():          "WheelSetEntry",
		reflect.TypeFor[[]store.WheelEntry]():        "WheelEntry",
		reflect.TypeFor[[]store.TireEntry]():         "TireEntry",
		reflect.TypeFor[[]store.MountingEntry]():     "TireMountingEntry",
		reflect.TypeFor[[]store.ChangeEntry]():       "WheelChangeEntry",
		reflect.TypeFor[[]store.InstallationEntry](): "InstallationEntry",
		reflect.TypeFor[[]wheel.Mileage]():           "TireMileage",
		reflect.TypeFor[[]wheel.Fitment]():           "Fitment",
	}[typ]
	if name == "" {
		return workListSchema(t, typ)
	}
	prop := map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/" + name}}
	switch name {
	case "WheelChangeEntry", "InstallationEntry":
		prop["maxItems"] = store.HistoryPageSize
	case "Fitment", "WheelItem":
		prop["minItems"] = 1
	}
	return prop
}

func describeWheelField(typ reflect.Type, name string, prop map[string]any, direction schemaDirection) {
	switch name {
	case "wheel_known_miles", "wheel_known_km":
		prop["description"] = "Distance recorded on this rim across vehicles and tire changes. Omitted without a measured period."
	case "wheel_incomplete":
		prop["description"] = "At least one period on this rim lacks a distance, or no installation is recorded."
	case "fitted_since":
		prop["description"] = "Start of uninterrupted use of this rim on this vehicle, including rotations and tire changes."
	case "fitted_change_id":
		prop["description"] = "Change that began the current uninterrupted use of this rim."
	case "fitted_reading":
		prop["description"] = "Odometer at the start of uninterrupted use, when recorded. Excludes synthetic readings."
	case "initial_wheel_set":
		prop["description"] = "Saved with the vehicle. Omit to create Road wheels without assuming a layout."
	case "empty":
		if typ == reflect.TypeFor[store.EquippedSet]() {
			prop["description"] = "No retained rims. Supply wheel_set_id on create to fill this set."
		}
	case "disposition":
		if typ == reflect.TypeFor[wheel.Set]() || typ == reflect.TypeFor[store.SetEntry]() {
			prop["description"] = "Optional reason ownership ended. Requires disposed_on."
		}
	case "disposed_on":
		prop["description"] = "End of ownership. Remove the rims from the vehicle first. Any tires still mounted go with them."
	case "starting_distance":
		prop["description"] = "Use before the first recorded installation. Supply the distance, unit and source together."
	case "fitted_unit", "starting_distance_unit":
		prop["enum"] = []any{"mi", "km"}
	case "starting_distance_source":
		prop["description"] = "Evidence for prior tire use, such as a previous owner's log."
	case "preferred_position":
		prop["pattern"] = "^[a-z][a-z0-9_]*$"
		prop["description"] = "Layout suggestion for a wheel without a previous installation on the vehicle."
	case "action":
		if typ == reflect.TypeFor[wheel.Operation]() {
			prop["enum"] = []string{"create", "install", "remove", "mount", "dismount", "replace"}
		}
	case "tire_mountings":
		if typ == reflect.TypeFor[mountingHistoryResponse]() {
			prop["maxItems"] = store.HistoryPageSize
		}
	case "work_record_service_id":
		prop["description"] = "Individual performed service ID from the vehicle's service credits."
	case "positions":
		if typ == reflect.TypeFor[wheel.InitialSet]() {
			prop["description"] = "Create one rim per preferred position. Omit when the layout is unknown."
			prop["items"] = map[string]string{"type": "string", "pattern": "^[a-z][a-z0-9_]*$"}
			prop["uniqueItems"] = true
			break
		}
		prop["description"] = "Include each affected position once. Omitted positions stay in place."
		if direction == requestSchema {
			prop["items"] = map[string]string{"$ref": "#/components/schemas/FitmentInput"}
		}
	case "position":
		if typ == reflect.TypeFor[wheel.Fitment]() || typ == reflect.TypeFor[store.InstallationEntry]() {
			prop["pattern"] = "^[a-z][a-z0-9_]*$"
			prop["description"] = "Consistent corner name such as left_front or right_rear_outer."
		}
	case "retired_on":
		switch typ {
		case reflect.TypeFor[wheel.Wheel](), reflect.TypeFor[wheel.Tire](), reflect.TypeFor[store.TireEntry](), reflect.TypeFor[store.WheelEntry]():
			prop["description"] = "Last day of use. Finish installations and dismount the tire first."
		}
	case "incomplete":
		if typ == reflect.TypeFor[wheel.Mileage]() {
			prop["description"] = "True when any period lacks a supported distance or there is neither a starting distance nor a recorded installation."
		}
	}
}

func constrainFitment(schema map[string]any) {
	schema["if"] = map[string]any{"required": []string{"remove"}, "properties": map[string]any{"remove": map[string]any{"const": true}}}
	schema["then"] = map[string]any{"properties": map[string]any{"wheel_id": map[string]string{"type": "null"}, "tire_mounting_id": map[string]string{"type": "null"}}}
	schema["else"] = map[string]any{"required": []string{"wheel_id"}, "properties": map[string]any{"wheel_id": map[string]string{"type": "string"}}}
}
