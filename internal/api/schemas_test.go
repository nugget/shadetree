package api

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/vehicle"
)

var updateOpenAPI = flag.Bool("update-openapi", false, "refresh the Go schemas in openapi.json")

type schemaDirection int

const (
	requestSchema schemaDirection = iota
	responseSchema
)

// Keep the document usable by offline clients and serve it without running
// a generator at startup. Only components.schemas comes from Go.
func TestOpenAPISchemas(t *testing.T) {
	var doc struct {
		Other      jsontext.Value `json:",embed"`
		Components struct {
			Other   jsontext.Value `json:",embed"`
			Schemas jsontext.Value `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal([]byte(openAPI), &doc); err != nil {
		t.Fatal(err)
	}
	schemas := map[string]any{
		"Error":              objectSchema(t, responseSchema, reflect.TypeFor[errorResponse]()),
		"Fleet":              objectSchema(t, responseSchema, reflect.TypeFor[fleetResponse]()),
		"VehicleSummary":     objectSchema(t, responseSchema, reflect.TypeFor[vehicle.Summary]()),
		"VehicleReceipt":     objectSchema(t, responseSchema, reflect.TypeFor[vehicleReceipt]()),
		"Vehicle":            objectSchema(t, responseSchema, reflect.TypeFor[vehicle.Vehicle]()),
		"VehicleReplacement": objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Vehicle]()),
		// A new vehicle has no odometer observations to link.
		"NewVehicle": objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Vehicle](), "odometer_in_id", "odometer_out_id"),
	}
	want, err := json.Marshal(schemas, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	if !*updateOpenAPI {
		got := doc.Components.Schemas
		if err := got.Compact(); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatal("OpenAPI schemas differ from Go types. Run just openapi and review the diff.")
		}
		return
	}
	doc.Components.Schemas = want
	data, err := json.Marshal(doc, jsontext.WithIndent("  "))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("openapi.json", append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func objectSchema(t *testing.T, direction schemaDirection, typ reflect.Type, omit ...string) map[string]any {
	t.Helper()
	properties := make(map[string]any)
	var required []string
	for field := range typ.Fields() {
		name, option, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" || !field.IsExported() || field.Anonymous ||
			(option != "" && option != "omitempty") {
			t.Fatalf("review JSON mapping for %s.%s", typ, field.Name)
		}
		if slices.Contains(omit, name) {
			continue
		}
		if option == "" {
			required = append(required, name)
		}
		prop := propertySchema(t, name, field.Type)
		// A write can explicitly clear a pointer. Reads omit nil fields.
		if direction == requestSchema && field.Type.Kind() == reflect.Pointer {
			prop["type"] = []any{prop["type"], "null"}
			if values, ok := prop["enum"].([]any); ok {
				prop["enum"] = append(values, nil)
			}
		}
		properties[name] = prop
	}
	return map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": properties}
}

// Describe the JSON representation of each supported type explicitly.
// Walking pgtype structs would expose driver fields absent from the wire.
func propertySchema(t *testing.T, name string, typ reflect.Type) map[string]any {
	t.Helper()
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	var prop map[string]any
	switch typ {
	case reflect.TypeFor[pgtype.UUID]():
		prop = map[string]any{"type": "string", "format": "uuid"}
	case reflect.TypeFor[pgtype.Date]():
		prop = map[string]any{"type": "string", "format": "date"}
	case reflect.TypeFor[int16]():
		prop = map[string]any{"type": "integer", "minimum": math.MinInt16, "maximum": math.MaxInt16}
	case reflect.TypeFor[string]():
		prop = map[string]any{"type": "string"}
	case reflect.TypeFor[[]vehicle.Summary]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/VehicleSummary"}}
	default:
		t.Fatalf("define the JSON representation for %s (%s)", name, typ)
	}
	switch name {
	case "display_name":
		prop["minLength"] = 1
		prop["description"] = "Include at least one non-space character."
	case "odometer_unit":
		prop["enum"] = []any{"mi", "km"}
		prop["description"] = "Expected unit for new odometer readings."
	case "first_in_service_on":
		prop["description"] = "First day in service. This may precede acquisition."
	case "retired_on":
		prop["description"] = "Removes the vehicle from the active fleet. Must be on or after acquisition."
	case "odometer_in_id", "odometer_out_id":
		prop["description"] = "ID of an existing odometer reading for this vehicle."
	}
	return prop
}
