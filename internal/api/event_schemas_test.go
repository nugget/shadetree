package api

import (
	"reflect"
	"testing"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

func addEventSchemas(t *testing.T, schemas map[string]any) {
	t.Helper()
	for name, typ := range map[string]reflect.Type{
		"Event":          reflect.TypeFor[vehicle.Event](),
		"EventEntry":     reflect.TypeFor[store.EventEntry](),
		"EventHistory":   reflect.TypeFor[eventsResponse](),
		"LogbookEntry":   reflect.TypeFor[vehicle.LogbookEntry](),
		"LogbookItem":    reflect.TypeFor[store.LogbookItem](),
		"LogbookHistory": reflect.TypeFor[logbookResponse](),
	} {
		schemas[name] = objectSchema(t, responseSchema, typ)
	}
	schemas["EventInput"] = objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Event]())
	schemas["LogbookInput"] = objectSchema(t, requestSchema, reflect.TypeFor[vehicle.LogbookEntry]())
	schemas["HistoryReassignment"] = objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Reassignment]())
}

func describeEventField(typ reflect.Type, name string, prop map[string]any) {
	switch name {
	case "kind":
		if typ == reflect.TypeFor[vehicle.Event]() || typ == reflect.TypeFor[store.EventEntry]() {
			prop["minLength"] = 1
			prop["description"] = "Site label such as road_trip or track_day."
		}
	case "author_id":
		prop["description"] = "Optional contributor from the technician directory. The authenticated editor is recorded separately."
	case "event_phase":
		prop["enum"] = []any{"pre", "post"}
		prop["description"] = "Preparation or follow-up. Requires event_id. Omit for an unphased request."
	case "event_id":
		prop["description"] = "Explicit link to an event on the same vehicle. Dates need not overlap."
	case "body":
		prop["description"] = "Markdown. A photo entry may omit the text."
	case "planned_start_on", "planned_finish_on":
		prop["description"] = "Planned local date. Retain when recording actual dates."
	case "finished_on":
		prop["description"] = "Actual last local day, inclusive."
	}
}
