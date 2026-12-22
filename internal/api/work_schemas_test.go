package api

import (
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/work"
)

func addWorkSchemas(t *testing.T, schemas map[string]any) {
	t.Helper()
	for name, typ := range map[string]reflect.Type{
		"Directory":      reflect.TypeFor[directoryResponse](),
		"DirectoryEntry": reflect.TypeFor[store.DirectoryEntry](),
		"Service":        reflect.TypeFor[work.Service](),
		"Workshop":       reflect.TypeFor[work.Workshop](),
		"WorkRecord":     reflect.TypeFor[work.Record](),
		"WorkEntry":      reflect.TypeFor[store.WorkEntry](),
		"WorkHistory":    reflect.TypeFor[visitsResponse](),
		"Performed":      reflect.TypeFor[work.Performed](),
		"Attempt":        reflect.TypeFor[work.Attempt](),
		"ServiceCredit":  reflect.TypeFor[store.ServiceCredit](),
		"CreditHistory":  reflect.TypeFor[creditsResponse](),
		"SquawkDetail":   reflect.TypeFor[store.SquawkDetail](),
		"SquawkEntry":    reflect.TypeFor[store.SquawkEntry](),
		"SquawkUpdate":   reflect.TypeFor[store.UpdateEntry](),
		"SquawkHistory":  reflect.TypeFor[squawksResponse](),
	} {
		schemas[name] = objectSchema(t, responseSchema, typ)
	}
	schemas["SquawkQueue"] = objectSchema(t, responseSchema, reflect.TypeFor[queueResponse]())
	for name, typ := range map[string]reflect.Type{
		"WorkInput":        reflect.TypeFor[work.Record](),
		"AttemptInput":     reflect.TypeFor[work.Attempt](),
		"WorkReassignment": reflect.TypeFor[vehicle.Reassignment](),
		"NewSquawk":        reflect.TypeFor[work.Request](),
		"SquawkCorrection": reflect.TypeFor[work.Correction](),
		"SquawkDecision":   reflect.TypeFor[work.Decision](),
	} {
		schemas[name] = objectSchema(t, requestSchema, typ)
	}
}

func workListSchema(t *testing.T, typ reflect.Type) map[string]any {
	t.Helper()
	if typ == reflect.TypeFor[[]pgtype.UUID]() {
		return map[string]any{"type": "array", "items": map[string]string{"type": "string", "format": "uuid"}, "uniqueItems": true}
	}
	schema := map[reflect.Type]string{
		reflect.TypeFor[[]store.DirectoryEntry](): "DirectoryEntry",
		reflect.TypeFor[[]store.WorkEntry]():      "WorkEntry",
		reflect.TypeFor[[]work.Performed]():       "Performed",
		reflect.TypeFor[[]work.Attempt]():         "Attempt",
		reflect.TypeFor[[]store.ServiceCredit]():  "ServiceCredit",
		reflect.TypeFor[[]store.SquawkEntry]():    "SquawkEntry",
		reflect.TypeFor[[]store.UpdateEntry]():    "SquawkUpdate",
	}[typ]
	if schema == "" {
		t.Fatalf("define the JSON representation for %s", typ)
	}
	prop := map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/" + schema}}
	if schema == "WorkEntry" || schema == "ServiceCredit" {
		prop["maxItems"] = store.HistoryPageSize
	}
	return prop
}

func describeWorkshopField(typ reflect.Type, name string, p map[string]any, direction schemaDirection) {
	switch name {
	case "origin":
		p["enum"] = []any{"operator", "vehicle", "maintenance", "schedule"}
		p["default"] = "operator"
	case "impact":
		p["enum"] = []any{"advisory", "restricted", "grounded"}
		if typ == reflect.TypeFor[work.Decision]() {
			p["enum"] = []any{"restricted", "grounded"}
		} else {
			p["default"] = "advisory"
		}
	case "vehicle_impact":
		p["enum"] = []any{"restricted", "grounded"}
		p["description"] = "Strongest unreleased restriction on this vehicle, possibly from another report."
	case "status":
		p["enum"] = []any{"accepted", "scheduled", "in_progress", "deferred", "monitoring"}
		if direction == responseSchema {
			p["enum"] = []any{"reported", "accepted", "scheduled", "in_progress", "deferred", "monitoring", "closed"}
		}
	case "kind":
		if typ == reflect.TypeFor[work.Decision]() {
			p["enum"] = []any{"observation", "finding", "progress", "restriction", "release", "closure", "reopening", "reassignment"}
		}
	case "added":
		if typ == reflect.TypeFor[store.UpdateEntry]() || typ == reflect.TypeFor[store.SquawkEntry]() || typ == reflect.TypeFor[store.SquawkDetail]() {
			p["description"] = "Server filing time."
		}
	case "closed", "released":
		p["description"] = "Server time of the explicit decision."
	case "provider_kind":
		p["enum"] = []any{"in_house", "external", "unknown"}
	case "work_kind":
		p["enum"] = []any{"maintenance", "repair", "modification", "mixed"}
	case "completed_on":
		p["description"] = "Last day of the visit. Omit while open. Only completed work earns credit."
	case "technicians":
		p["description"] = "Participant account IDs for in-house work. The editor gets no automatic credit."
	case "review_unit":
		p["enum"] = []any{"mi", "km"}
	case "due_on":
		p["description"] = "Last day by which work should be complete, independent of the appointment and review."
	case "review_odometer":
		p["description"] = "Absolute meter target. Include review_unit."
	case "name", "summary", "reason":
		p["minLength"] = 1
	case "squawks":
		if typ == reflect.TypeFor[squawksResponse]() {
			p["maxItems"] = store.HistoryPageSize
		}
		if direction == requestSchema {
			p["items"] = map[string]string{"$ref": "#/components/schemas/AttemptInput"}
		}
	}
}
