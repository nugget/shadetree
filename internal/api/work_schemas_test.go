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
		"RecordedCost":     reflect.TypeFor[store.RecordedCost](),
		"Expense":          reflect.TypeFor[vehicle.Expense](),
		"ExpenseEntry":     reflect.TypeFor[store.ExpenseEntry](),
		"ExpenseHistory":   reflect.TypeFor[expensesResponse](),
		"WorkCost":         reflect.TypeFor[work.Cost](),
		"WorkCostHistory":  reflect.TypeFor[workCostsResponse](),
		"WorkSplit":        reflect.TypeFor[work.Split](),
		"ServiceSchedule":  reflect.TypeFor[work.Schedule](),
		"ScheduleEntry":    reflect.TypeFor[store.ScheduleEntry](),
		"ScheduleHistory":  reflect.TypeFor[schedulesResponse](),
		"ServiceReminder":  reflect.TypeFor[store.ServiceReminder](),
		"ServiceReminders": reflect.TypeFor[store.ReminderPage](),
		"Directory":        reflect.TypeFor[directoryResponse](),
		"DirectoryEntry":   reflect.TypeFor[store.DirectoryEntry](),
		"Service":          reflect.TypeFor[work.Service](),
		"ServiceDirectory": reflect.TypeFor[servicesResponse](),
		"ServiceEntry":     reflect.TypeFor[store.ServiceEntry](),
		"Workshop":         reflect.TypeFor[work.Workshop](),
		"WorkUpdate":       reflect.TypeFor[work.Post](),
		"JournalHistory":   reflect.TypeFor[journalResponse](),
		"JournalEntry":     reflect.TypeFor[store.JournalEntry](),
		"WorkRecord":       reflect.TypeFor[work.Record](),
		"WorkEntry":        reflect.TypeFor[store.WorkEntry](),
		"WorkHistory":      reflect.TypeFor[visitsResponse](),
		"Performed":        reflect.TypeFor[work.Performed](),
		"Attempt":          reflect.TypeFor[work.Attempt](),
		"ServiceCredit":    reflect.TypeFor[store.ServiceCredit](),
		"CreditHistory":    reflect.TypeFor[creditsResponse](),
		"SquawkDetail":     reflect.TypeFor[store.SquawkDetail](),
		"SquawkEntry":      reflect.TypeFor[store.SquawkEntry](),
		"SquawkUpdate":     reflect.TypeFor[store.UpdateEntry](),
		"SquawkHistory":    reflect.TypeFor[squawksResponse](),
	} {
		schemas[name] = objectSchema(t, responseSchema, typ)
	}
	schemas["SquawkQueue"] = objectSchema(t, responseSchema, reflect.TypeFor[queueResponse]())
	for name, typ := range map[string]reflect.Type{
		"ExpenseInput":     reflect.TypeFor[vehicle.Expense](),
		"WorkSplitInput":   reflect.TypeFor[work.Split](),
		"ScheduleInput":    reflect.TypeFor[work.Schedule](),
		"PerformedInput":   reflect.TypeFor[work.Performed](),
		"WorkUpdateInput":  reflect.TypeFor[work.Post](),
		"WorkInput":        reflect.TypeFor[work.Record](),
		"WorkCheckpoint":   reflect.TypeFor[work.Checkpoint](),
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
		reflect.TypeFor[[]store.RecordedCost]():    "RecordedCost",
		reflect.TypeFor[[]store.ExpenseEntry]():    "ExpenseEntry",
		reflect.TypeFor[[]work.Cost]():             "WorkCost",
		reflect.TypeFor[[]work.Split]():            "WorkSplit",
		reflect.TypeFor[[]store.ScheduleEntry]():   "ScheduleEntry",
		reflect.TypeFor[[]store.ServiceReminder](): "ServiceReminder",
		reflect.TypeFor[[]store.DirectoryEntry]():  "DirectoryEntry",
		reflect.TypeFor[[]store.ServiceEntry]():    "ServiceEntry",
		reflect.TypeFor[[]store.JournalEntry]():    "JournalEntry",
		reflect.TypeFor[[]store.WorkEntry]():       "WorkEntry",
		reflect.TypeFor[[]work.Performed]():        "Performed",
		reflect.TypeFor[[]work.Attempt]():          "Attempt",
		reflect.TypeFor[[]store.ServiceCredit]():   "ServiceCredit",
		reflect.TypeFor[[]store.SquawkEntry]():     "SquawkEntry",
		reflect.TypeFor[[]store.UpdateEntry]():     "SquawkUpdate",
	}[typ]
	if schema == "" {
		t.Fatalf("define the JSON representation for %s", typ)
	}
	prop := map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/" + schema}}
	switch schema {
	case "JournalEntry", "WorkEntry", "ServiceCredit", "ScheduleEntry", "ExpenseEntry", "WorkCost":
		prop["maxItems"] = store.HistoryPageSize
	}
	return prop
}

func describeWorkshopField(typ reflect.Type, name string, p map[string]any, direction schemaDirection) {
	if typ == reflect.TypeFor[store.JournalEntry]() {
		switch name {
		case "added":
			p["description"] = "Filing time in UTC."
		case "kind":
			p["enum"] = []string{"update", "measurement"}
			p["description"] = "The ID identifies a work update or a linked measurement set."
		case "added_by":
			p["description"] = "Account that filed the original, independent of technician credit."
		}
	}
	if typ == reflect.TypeFor[work.Post]() && name == "media_ids" {
		p["description"] = "Previously uploaded originals. Provide files, nonblank notes or both. Preserve the visible IDs in order on PUT."
	}
	switch name {
	case "checkpoint":
		p["enum"] = []string{"in", "out"}
		p["description"] = "Fill the empty intake or outgoing checkpoint on this visit."
	case "recorded_costs":
		p["description"] = "All recorded fuel, completed visits, registrations and standalone expenses by currency. A final row without currency counts records missing an amount or currency. Absent categories have no known total."
	case "fuel_records":
		p["description"] = "Fuel fills included in records for this row. Sum across all rows for the vehicle's fill count. The row without a currency counts fills missing a cost or currency."
	case "fuel_total":
		p["description"] = "Total cost of fuel fills in this currency. Omitted when the row contains no priced fills."
	case "indicator":
		p["enum"] = work.ServiceIndicators()
		p["description"] = "Shared dashboard symbol. Omit both indicator fields for the service wrench."
	case "indicator_png":
		p["description"] = "Custom lamp instead of indicator. Supply a base64 square PNG up to 64 pixels wide with transparency or dark ink on white. Only the monochrome mask is kept."
	case "projected_on":
		p["description"] = "Workshop day advanced by the requested months. Present for nonzero time or travel, even if reminders is empty."
	case "first_interval_on":
		p["description"] = "First day in service plus the rolling interval. Used only to check for missing history when there is no baseline."
	case "first_interval_odometer":
		p["description"] = "Rolling interval measured from zero in distance_unit. Used only to check for missing history when there is no baseline."
	case "within_first_interval":
		p["description"] = "True when a rolling rule lacks a credit, anchor and explicit first limits, and every configured interval can be checked from new and is still within its limit. Status remains unknown."
	case "projected_history_gap":
		p["description"] = "True when the projection passes a limit that is still within the first interval today. Check for missing work. Neither status counts as due."
	case "projected_status":
		p["enum"] = []any{"overdue", "due", "upcoming", "unknown"}
		p["description"] = "Status at projected_on with the requested extra travel. The targets and evidence stay fixed."
	case "splits":
		p["description"] = "Shares must add up exactly to cost. Keep the complete list on PUT or send [] to clear it. Services and payment belong to the visit."
		if direction == requestSchema {
			p["items"] = map[string]string{"$ref": "#/components/schemas/WorkSplitInput"}
		}
	case "amount":
		p["description"] = "Share of the visit cost in the original currency."
	case "split_status":
		p["enum"] = []any{"split", "unsplit", "unbalanced"}
	case "cost":
		if typ == reflect.TypeFor[work.Cost]() {
			p["description"] = "One share when split, otherwise the entire visit cost. Omitted if unknown."
		}
	case "incurred_on":
		p["description"] = "Local transaction date, even when coverage starts later."
	case "category", "description":
		if typ == reflect.TypeFor[vehicle.Expense]() || typ == reflect.TypeFor[store.ExpenseEntry]() {
			p["minLength"] = 1
		}
	case "schedule_kind":
		p["enum"] = []any{"rolling", "fixed", "one_time"}
	case "first_months", "interval_months", "occurrence":
		p["minimum"] = 1
		if name == "occurrence" {
			p["description"] = "One-based milestone number. One-time schedules use 1. Rolling rules omit this field."
		}
	case "enabled":
		p["default"] = false
		p["description"] = "Include this rule in fleet reminders."
	case "source":
		if typ == reflect.TypeFor[work.Schedule]() || typ == reflect.TypeFor[store.ScheduleEntry]() || typ == reflect.TypeFor[store.ServiceReminder]() {
			p["enum"] = []any{"owner", "manufacturer"}
		}
	case "anchor_on":
		p["description"] = "Calendar origin for the first limit. Otherwise use the vehicle’s first day in service."
	case "services":
		if direction == requestSchema {
			p["items"] = map[string]string{"$ref": "#/components/schemas/PerformedInput"}
		}
	case "origin":
		switch typ {
		case reflect.TypeFor[work.Request](), reflect.TypeFor[work.Correction](), reflect.TypeFor[store.SquawkDetail](), reflect.TypeFor[store.SquawkEntry]():
			p["enum"] = []any{"operator", "vehicle", "maintenance", "schedule"}
			p["default"] = "operator"
		}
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
		if typ == reflect.TypeFor[store.ServiceReminder]() {
			p["enum"] = []any{"overdue", "due", "upcoming", "unknown"}
			return
		}
		p["enum"] = []any{"accepted", "scheduled", "in_progress", "deferred", "monitoring"}
		if direction == responseSchema {
			p["enum"] = []any{"reported", "accepted", "scheduled", "in_progress", "deferred", "monitoring", "closed"}
		}
	case "kind":
		if typ == reflect.TypeFor[work.Decision]() {
			p["enum"] = []any{"observation", "finding", "progress", "restriction", "release", "closure", "reopening", "reassignment"}
		}
	case "disposition":
		switch typ {
		case reflect.TypeFor[work.Decision]():
			p["description"] = "Reason for closing the squawk. Required for closure. Omit for other decisions."
		case reflect.TypeFor[store.SquawkDetail](), reflect.TypeFor[store.SquawkEntry]():
			p["description"] = "Reason the squawk was closed. Omitted while open."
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
		if typ == reflect.TypeFor[work.Split]() {
			p["enum"] = []any{"maintenance", "repair", "modification"}
		}
	case "completed_on":
		p["description"] = "Last day of the visit. Omit while open. Only completed work earns credit."
	case "technicians":
		p["description"] = "Participant account IDs for in-house work. The editor gets no automatic credit."
	case "review_unit":
		p["enum"] = []any{"mi", "km"}
	case "due_on":
		if typ == reflect.TypeFor[store.ServiceReminder]() {
			p["description"] = "Calendar target for the next service."
			return
		}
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
