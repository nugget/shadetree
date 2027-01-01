package api

import (
	"reflect"
	"testing"

	"github.com/nugget/shadetree/internal/measurement"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

func addMeasurementSchemas(t *testing.T, schemas map[string]any) {
	t.Helper()
	for name, typ := range map[string]reflect.Type{
		"Metric":             reflect.TypeFor[measurement.Metric](),
		"MetricEntry":        reflect.TypeFor[store.MetricEntry](),
		"MetricDirectory":    reflect.TypeFor[metricsResponse](),
		"MeasurementSet":     reflect.TypeFor[measurement.Set](),
		"MeasurementEntry":   reflect.TypeFor[store.MeasurementEntry](),
		"MeasurementHistory": reflect.TypeFor[measurementsResponse](),
	} {
		schemas[name] = objectSchema(t, responseSchema, typ)
	}
	schemas["MeasurementReassignment"] = objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Reassignment]())
	for name, item := range map[string]string{"NewMeasurementSet": "NewMeasurement", "MeasurementReplacement": "MeasurementInput"} {
		typ := reflect.TypeFor[measurement.Set]()
		if name == "NewMeasurementSet" {
			typ = reflect.TypeFor[measurement.NewSet]()
		}
		schema := objectSchema(t, requestSchema, typ)
		if typ == reflect.TypeFor[measurement.NewSet]() {
			schema["not"] = map[string]any{"required": []string{"odometer", "odometer_reading_id"},
				"properties": map[string]any{"odometer": map[string]string{"type": "object"}, "odometer_reading_id": map[string]string{"type": "string"}}}
			schema["examples"] = []any{map[string]any{
				"vehicle_id": "01947b6a-cb00-7000-8000-000000000001", "observed_on": "2026-06-14",
				"odometer": map[string]any{"reading": 12000, "unit": "mi"}, "media_id": "01947b6a-cb00-7000-8000-000000000005",
				"readings": []any{map[string]any{"metric_id": "01947b6a-cb00-7000-8000-000000000044", "def_report": "empty", "value": 500, "unit": "mi"}},
			}}
		}
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatal("missing measurement set fields")
		}
		readings, ok := props["readings"].(map[string]any)
		if !ok {
			t.Fatal("missing readings list")
		}
		readings["items"] = map[string]string{"$ref": "#/components/schemas/" + item}
		readings["contains"] = map[string]any{"required": []string{"def_report"}, "properties": map[string]any{"def_report": map[string]string{"type": "string"}}}
		readings["minContains"], readings["maxContains"] = 0, 1
		schemas[name] = schema
	}
	// Nil input fields are absent. Require one concrete result, including a
	// boolean false, trace or numeric zero. A trace carries no numeric value.
	for _, r := range []struct {
		name      string
		typ       reflect.Type
		direction schemaDirection
	}{
		{"NewMeasurement", reflect.TypeFor[measurement.Result](), requestSchema},
		{"MeasurementInput", reflect.TypeFor[measurement.Reading](), requestSchema},
		{"Measurement", reflect.TypeFor[measurement.Reading](), responseSchema},
	} {
		schema := objectSchema(t, r.direction, r.typ)
		if r.direction == responseSchema {
			required, ok := schema["required"].([]string)
			if !ok {
				t.Fatal("missing required reading fields")
			}
			schema["required"] = append(required, "id")
		}
		null := map[string]string{"type": "null"}
		trace := map[string]any{"enum": []string{"TR", "trace"}}
		schema["oneOf"] = []any{
			map[string]any{"required": []string{"qualifier", "unit"}, "properties": map[string]any{
				"qualifier": trace, "unit": map[string]string{"type": "string"}, "value": null, "boolean_value": null}},
			map[string]any{"required": []string{"value", "unit"}, "properties": map[string]any{
				"qualifier": map[string]any{"not": trace}, "value": map[string]string{"type": "number"}, "unit": map[string]string{"type": "string"}, "boolean_value": null}},
			map[string]any{"required": []string{"boolean_value"}, "properties": map[string]any{
				"boolean_value": map[string]string{"type": "boolean"}, "value": null, "unit": null, "qualifier": null}},
		}
		schemas[r.name] = schema
	}
}

func describeMeasurementField(typ reflect.Type, name string, prop map[string]any) {
	switch typ {
	case reflect.TypeFor[measurement.Result](), reflect.TypeFor[measurement.Reading]():
		switch name {
		case "unit":
			delete(prop, "enum")
			prop["description"] = "Original unit for a numeric result, such as mm, ppm or Shore A."
			prop["minLength"] = 1
		case "def_report":
			prop["enum"] = []any{"empty", "restriction", "level", "warning", "refill", "cleared"}
			prop["description"] = "One diesel exhaust fluid report per set. Use empty or restriction for remaining mi or km (0 to under 10 billion), level for a warning in % (0 to 100), or warning, refill or cleared with boolean_value true. Keep up to four decimal places. Omit qualifier, point, position and tire_id."
		}
	case reflect.TypeFor[measurement.NewSet]():
		switch name {
		case "odometer":
			prop["description"] = "Save a new observed reading at the same time as this set. Omit when supplying odometer_reading_id."
		case "media_id":
			prop["description"] = "Attach this uploaded original to the set in the same transaction."
		}
	}
}
