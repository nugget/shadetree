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
		schema := objectSchema(t, requestSchema, reflect.TypeFor[measurement.Set]())
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatal("missing measurement set fields")
		}
		readings, ok := props["readings"].(map[string]any)
		if !ok {
			t.Fatal("missing readings list")
		}
		readings["items"] = map[string]string{"$ref": "#/components/schemas/" + item}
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
