package api

import (
	"reflect"
	"testing"
)

func TestOpenAPINullability(t *testing.T) {
	t.Parallel()
	schemas := readReference(t).Components.Schemas
	textOrNull := []any{"string", "null"}
	unitsOrNull := []any{"mi", "km", nil}
	dates := []any{"iso", "mdy", "dmy", "dmy_dot", "mdy_text", "dmy_text"}
	for _, tc := range []struct {
		schema, field string
		kind          any
		format        string
		enum          []any
	}{
		{"Account", "role", "string", "", []any{"viewer", "member", "admin"}},
		{"PreferencePatch", "appearance", textOrNull, "", []any{"system", "light", "dark", nil}},
		{"PreferencePatch", "vehicle_sort", textOrNull, "", []any{"alphabetical", "recent", "custom", nil}},
		{"PreferencePatch", "vehicle_order", []any{"array", "null"}, "", nil},
		{"PreferencePatch", "distance_unit", textOrNull, "", unitsOrNull},
		{"PreferencePatch", "date_format", textOrNull, "", append(dates, nil)},
		{"PreferencePatch", "time_format", textOrNull, "", []any{"12h", "24h", nil}},
		{"Preferences", "vehicle_order", "array", "", nil},
		{"Preferences", "distance_unit", "string", "", []any{"mi", "km"}},
		{"Preferences", "date_format", "string", "", dates},
		{"Preferences", "time_format", "string", "", []any{"12h", "24h"}},
		{"RegistrationInput", "starts_on", textOrNull, "date", nil},
		{"Registration", "expires_on", "string", "date", nil},
		{"RegistrationRenewal", "days_until_renewal", "integer", "int32", nil},
		{"AttachmentInput", "registration_id", textOrNull, "uuid", nil},
		{"EventInput", "planned_start_on", textOrNull, "date", nil},
		{"LogbookInput", "occurred_at", textOrNull, "date-time", nil},
		{"NewSquawk", "event_phase", textOrNull, "", []any{"pre", "post", nil}},
		{"AttachmentInput", "logbook_entry_id", textOrNull, "uuid", nil},
		{"AttachmentInput", "event_id", textOrNull, "uuid", nil},
		{"ReadingInput", "observed_at", textOrNull, "date-time", nil},
		{"ReadingInput", "unit", "string", "", []any{"mi", "km"}},
		{"NewFill", "card_present", []any{"boolean", "null"}, "", nil},
		{"NewFill", "odometer", []any{"object", "null"}, "", nil},
		{"NewFill", "cost", []any{"number", "null"}, "", nil},
		{"FillReplacement", "odometer_reading_id", textOrNull, "uuid", nil},
		{"FuelFill", "volume", "number", "", nil},
		{"Measurement", "unit", "string", "", nil},
		{"NewMeasurement", "unit", textOrNull, "", nil},
		{"NewMeasurement", "value", []any{"number", "null"}, "", nil},
		{"MeasurementInput", "id", textOrNull, "uuid", nil},
		{"Measurement", "boolean_value", "boolean", "", nil},
		{"Metric", "result_kind", "string", "", []any{"numeric", "boolean"}},
		{"FillEntry", "unit_price", "number", "", nil},
		{"NewVehicle", "initial_wheel_set", []any{"object", "null"}, "", nil},
		{"WheelSetInput", "disposed_on", textOrNull, "date", nil},
		{"WheelInput", "offset_mm", []any{"number", "null"}, "", nil},
		{"TireInput", "starting_distance_unit", textOrNull, "", unitsOrNull},
		{"NewVehicle", "make", textOrNull, "", nil},
		{"NewVehicle", "model_year", []any{"integer", "null"}, "", nil},
		{"NewVehicle", "acquired_on", textOrNull, "date", nil},
		{"NewVehicle", "odometer_unit", textOrNull, "", unitsOrNull},
		{"NewVehicle", "display_color", textOrNull, "", nil},
		{"NewVehicle", "front_tire_pressure", []any{"number", "null"}, "", nil},
		{"VehicleReplacement", "tire_pressure_unit", textOrNull, "", []any{"psi", "bar", "kPa", nil}},
		{"Vehicle", "tire_pressure_unit", "string", "", []any{"psi", "bar", "kPa"}},
		{"VehicleReplacement", "thumbnail_attachment_id", textOrNull, "uuid", nil},
		{"VehicleSummary", "display_color", "string", "", nil},
		{"VehicleSummary", "thumbnail_attachment_id", "string", "uuid", nil},
		{"VehicleSummary", "thumbnail_media_id", "string", "uuid", nil},
		{"VehicleReplacement", "odometer_unit", textOrNull, "", unitsOrNull},
		{"VehicleReplacement", "odometer_in_id", textOrNull, "uuid", nil},
		{"VehicleReplacement", "odometer_out_id", textOrNull, "uuid", nil},
		{"VehicleReplacement", "display_name", "string", "", nil},
		{"Vehicle", "odometer_in_id", "string", "uuid", nil},
		{"VehicleSummary", "odometer_unit", "string", "", []any{"mi", "km"}},
	} {
		prop := schemas[tc.schema].Properties[tc.field]
		if !reflect.DeepEqual(prop.Type, tc.kind) || prop.Format != tc.format || !reflect.DeepEqual(prop.Enum, tc.enum) {
			t.Errorf("%s.%s = %+v, want type %v, format %q and enum %v", tc.schema, tc.field, prop, tc.kind, tc.format, tc.enum)
		}
	}
	for _, name := range []string{"odometer_in_id", "odometer_out_id", "thumbnail_attachment_id", "thumbnail_media_id"} {
		if _, ok := schemas["NewVehicle"].Properties[name]; ok {
			t.Errorf("creation must omit %s", name)
		}
	}
}
