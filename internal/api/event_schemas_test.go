package api

import (
	"reflect"
	"testing"

	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/work"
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
	schemas["EventReading"] = objectSchema(t, responseSchema, reflect.TypeFor[vehicle.EventReading]())
	schemas["EventReadingInput"] = objectSchema(t, requestSchema, reflect.TypeFor[vehicle.EventReading]())
	schemas["EventVehicle"] = objectSchema(t, responseSchema, reflect.TypeFor[vehicle.EventVehicle]())
	schemas["EventVehicleInput"] = objectSchema(t, requestSchema, reflect.TypeFor[vehicle.EventVehicle]())
	schemas["EventReplacement"] = objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Event]())
	create := objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Event]())
	create["required"] = []string{"kind", "name"}
	schemas["EventInput"] = create
	schemas["LogbookInput"] = objectSchema(t, requestSchema, reflect.TypeFor[vehicle.LogbookEntry]())
	schemas["HistoryReassignment"] = objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Reassignment]())
}

func describeEventField(typ reflect.Type, name string, prop map[string]any) {
	switch name {
	case "role":
		if typ == reflect.TypeFor[vehicle.EventReading]() {
			prop["enum"] = []any{"start", "finish"}
			prop["description"] = "Boundary identified by the source. At most one of each per vehicle. Omit for other explicit evidence."
		}
	case "origin", "reading_origin":
		switch typ {
		case reflect.TypeFor[vehicle.OdometerReading](), reflect.TypeFor[work.Checkpoint](), reflect.TypeFor[store.ReadingEntry](), reflect.TypeFor[store.ActivityEntry](), reflect.TypeFor[store.ServiceCredit]():
			prop["enum"] = []any{"observed", "reported", "synthetic"}
			prop["description"] = "Direct observation, value reported by another source, or reconstruction. Omit if unknown. Synthetic readings cannot establish fuel, service or tire mileage or the current odometer."
		case reflect.TypeFor[fuel.Meter]():
			prop["enum"] = []any{"observed", "reported"}
			prop["description"] = "Direct observation or value reported by another source. Omit if unknown."
		}
	case "kind":
		if typ == reflect.TypeFor[vehicle.Event]() || typ == reflect.TypeFor[store.EventEntry]() {
			prop["minLength"] = 1
			prop["description"] = "Site label such as road_trip or track_day."
		}
	case "planned":
		prop["description"] = "Whether this vehicle was expected to go. Omit if unknown."
	case "attended":
		prop["description"] = "Whether this vehicle went. Omit until known, even after the event."
	case "location":
		prop["description"] = "Venue or location as recorded by the source."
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
