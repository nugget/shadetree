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
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/measurement"
	"github.com/nugget/shadetree/internal/media"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/wheel"
	"github.com/nugget/shadetree/internal/work"
)

var updateOpenAPI = flag.Bool("update-openapi", false, "refresh schemas and permissions in openapi.json")

type schemaDirection int

const (
	requestSchema schemaDirection = iota
	responseSchema
)

// Keep the document usable by offline clients and serve it without running
// a generator at startup. Go supplies field schemas and route permissions.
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
		"Error":                    objectSchema(t, responseSchema, reflect.TypeFor[errorResponse]()),
		"Fleet":                    objectSchema(t, responseSchema, reflect.TypeFor[fleetResponse]()),
		"VehicleSummary":           objectSchema(t, responseSchema, reflect.TypeFor[vehicle.Summary]()),
		"VehicleReceipt":           objectSchema(t, responseSchema, reflect.TypeFor[recordReceipt]()),
		"RecordReceipt":            objectSchema(t, responseSchema, reflect.TypeFor[recordReceipt]()),
		"ReadingReassignment":      objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Reassignment]()),
		"FillReassignment":         objectSchema(t, requestSchema, reflect.TypeFor[fuel.Reassignment]()),
		"ReadingInput":             objectSchema(t, requestSchema, reflect.TypeFor[vehicle.OdometerReading]()),
		"OdometerReading":          objectSchema(t, responseSchema, reflect.TypeFor[vehicle.OdometerReading]()),
		"ReadingEntry":             objectSchema(t, responseSchema, reflect.TypeFor[store.ReadingEntry]()),
		"VehicleOverview":          objectSchema(t, responseSchema, reflect.TypeFor[store.Overview]()),
		"ActivityHistory":          objectSchema(t, responseSchema, reflect.TypeFor[store.ActivityPage]()),
		"ActivityEntry":            objectSchema(t, responseSchema, reflect.TypeFor[store.ActivityEntry]()),
		"ActivityCount":            objectSchema(t, responseSchema, reflect.TypeFor[store.ActivityCount]()),
		"ReadingHistory":           objectSchema(t, responseSchema, reflect.TypeFor[readingsResponse]()),
		"RegistrationInput":        objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Registration]()),
		"Registration":             objectSchema(t, responseSchema, reflect.TypeFor[vehicle.Registration]()),
		"RegistrationReassignment": objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Reassignment]()),
		"RegistrationEntry":        objectSchema(t, responseSchema, reflect.TypeFor[store.RegistrationEntry]()),
		"RegistrationHistory":      objectSchema(t, responseSchema, reflect.TypeFor[registrationsResponse]()),
		"RegistrationRenewal":      objectSchema(t, responseSchema, reflect.TypeFor[vehicle.RegistrationRenewal]()),
		"RegistrationRenewals":     objectSchema(t, responseSchema, reflect.TypeFor[registrationRenewalsResponse]()),
		"NewFill":                  objectSchema(t, requestSchema, reflect.TypeFor[fuel.Purchase]()),
		"FillReplacement":          objectSchema(t, requestSchema, reflect.TypeFor[fuel.Replacement]()),
		"FuelFill":                 objectSchema(t, responseSchema, reflect.TypeFor[fuel.Fill]()),
		"FillEntry":                objectSchema(t, responseSchema, reflect.TypeFor[store.FillEntry]()),
		"FillHistory":              objectSchema(t, responseSchema, reflect.TypeFor[fillsResponse]()),
		"MediaEntry":               objectSchema(t, responseSchema, reflect.TypeFor[store.MediaEntry]()),
		"MediaList":                objectSchema(t, responseSchema, reflect.TypeFor[mediaResponse]()),
		"MediaUpload":              uploadSchema(t),
		"FileContent":              fileSchema(),
		"MediaPreview":             fileSchema(),
		"MediaMetadata":            objectSchema(t, requestSchema, reflect.TypeFor[media.Metadata]()),
		"Original":                 objectSchema(t, responseSchema, reflect.TypeFor[store.Original]()),
		"AttachmentInput":          objectSchema(t, requestSchema, reflect.TypeFor[media.HistoryAttachment]()),
		"Attachment":               objectSchema(t, responseSchema, reflect.TypeFor[media.HistoryAttachment]()),
		"AttachmentEntry":          objectSchema(t, responseSchema, reflect.TypeFor[store.AttachmentEntry]()),
		"AttachmentHistory":        objectSchema(t, responseSchema, reflect.TypeFor[attachmentsResponse]()),
		"Vehicle":                  objectSchema(t, responseSchema, reflect.TypeFor[vehicle.Vehicle]()),
		"VehicleReplacement":       objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Vehicle]()),
		// A new vehicle has no readings or attachments to link.
		"NewVehicle": objectSchema(t, requestSchema, reflect.TypeFor[vehicle.Vehicle](), "odometer_in_id", "odometer_out_id", "thumbnail_attachment_id"),
	}
	addAccountSchemas(t, schemas)
	addSiteSchemas(t, schemas)
	schemas["About"] = objectSchema(t, responseSchema, reflect.TypeFor[aboutResponse]())
	addWebSchemas(t, schemas)
	addWorkSchemas(t, schemas)
	addEventSchemas(t, schemas)
	addWheelSchemas(t, schemas)
	addMeasurementSchemas(t, schemas)
	want, err := json.Marshal(schemas, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	doc.Components.Schemas = want
	doc.Other = describeRoles(t, doc.Other)
	data, err := json.Marshal(doc, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if !*updateOpenAPI {
		if !bytes.Equal(data, []byte(openAPI)) {
			t.Fatal("OpenAPI differs from Go schemas or route permissions. Run just openapi and review the diff.")
		}
		return
	}
	if err := os.WriteFile("openapi.json", data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fileSchema() map[string]any {
	return map[string]any{"type": "string", "format": "binary"}
}

// Multipart has text fields and a separate binary part. The file part
// can supply the name and MIME type, so every text field is optional.
func uploadSchema(t *testing.T) map[string]any {
	t.Helper()
	form := objectSchema(t, responseSchema, reflect.TypeFor[media.Metadata]())
	props, ok := form["properties"].(map[string]any)
	if !ok {
		t.Fatal("missing upload fields")
	}
	props["file"] = fileSchema()
	form["required"] = []string{"file"}
	return form
}

func objectSchema(t *testing.T, direction schemaDirection, typ reflect.Type, omit ...string) map[string]any {
	t.Helper()
	properties := make(map[string]any)
	var required []string
	for _, field := range reflect.VisibleFields(typ) {
		// The purchase and history entries embed the same writable fields.
		if field.Anonymous && field.Tag.Get("json") == "" {
			switch field.Type {
			case reflect.TypeFor[site.Identity](), reflect.TypeFor[account.Profile]():
				continue
			case reflect.TypeFor[measurement.Observation](), reflect.TypeFor[measurement.Set](), reflect.TypeFor[measurement.Metric](), reflect.TypeFor[measurement.Result]():
				continue
			case reflect.TypeFor[work.Service](), reflect.TypeFor[work.Schedule](), reflect.TypeFor[work.Deadline](), reflect.TypeFor[work.Report](), reflect.TypeFor[work.Request](), reflect.TypeFor[work.Squawk](), reflect.TypeFor[work.Record](), reflect.TypeFor[work.Visit]():
				continue
			case reflect.TypeFor[wheel.Set](), reflect.TypeFor[wheel.Wheel](), reflect.TypeFor[wheel.Tire](), reflect.TypeFor[wheel.Mounting](), reflect.TypeFor[wheel.Checkpoint](), reflect.TypeFor[wheel.Change](), reflect.TypeFor[wheel.Installation]():
				continue
			case reflect.TypeFor[vehicle.Participation](), reflect.TypeFor[vehicle.EventDetails](), reflect.TypeFor[vehicle.Expense](), reflect.TypeFor[vehicle.Event](), reflect.TypeFor[vehicle.LogbookEntry]():
				continue
			case reflect.TypeFor[vehicle.Registration](), reflect.TypeFor[fuel.Fill](), reflect.TypeFor[vehicle.OdometerReading](), reflect.TypeFor[media.Metadata](), reflect.TypeFor[media.HistoryAttachment]():
				continue
			}
		}
		name, option, _ := strings.Cut(field.Tag.Get("json"), ",")
		// Each patch field accepts the corresponding response value or a null reset.
		if typ == reflect.TypeFor[account.Patch]() {
			value, ok := reflect.TypeFor[account.Preferences]().FieldByName(field.Name)
			if !ok || value.Tag.Get("json") != name || option != "omitzero" {
				t.Fatalf("review preference mapping for %s", field.Name)
			}
			field.Type, option = reflect.PointerTo(value.Type), "omitempty"
		}
		if name == "" || name == "-" || !field.IsExported() || field.Anonymous ||
			(option != "" && option != "omitempty") {
			t.Fatalf("review JSON mapping for %s.%s", typ, field.Name)
		}
		if slices.Contains(omit, name) {
			continue
		}
		defaulted := direction == requestSchema && (name == "partial" || name == "fuel_economy_reset" || name == "enabled")
		if option == "" && !defaulted {
			required = append(required, name)
		}
		prop := propertySchema(t, name, field.Type, direction)
		describeAccountField(name, prop, direction)
		describeUserField(typ, name, prop)
		describeSiteField(typ, name, prop)
		if typ == reflect.TypeFor[vehicle.Vehicle]() || typ == reflect.TypeFor[vehicle.Summary]() {
			describeVehicleField(name, prop)
		}
		describeAboutField(typ, name, prop)
		describeWorkshopField(typ, name, prop, direction)
		describeEventField(typ, name, prop)
		if name == "kind" && (typ == reflect.TypeFor[store.ActivityEntry]() || typ == reflect.TypeFor[store.ActivityCount]()) {
			prop["enum"] = activityKinds
		}
		describeWheelField(typ, name, prop, direction)
		if direction == requestSchema && actualDateField(typ, name) {
			description, _ := prop["description"].(string)
			prop["description"] = strings.TrimSpace(description + " Use 1885 through tomorrow on the workshop calendar.")
		}
		if name == "unit" && (typ == reflect.TypeFor[measurement.Result]() || typ == reflect.TypeFor[measurement.Reading]()) {
			delete(prop, "enum")
			prop["description"] = "Original unit for a numeric result, such as mm, ppm or Shore A."
			prop["minLength"] = 1
		}
		if name == "odometer_reading_id" && typ == reflect.TypeFor[fuel.Replacement]() {
			prop["description"] = "Keep the existing ID for a paired edit. Otherwise supply a reading on this vehicle or omit to unlink."
		} else if name == "odometer_reading_id" && typ == reflect.TypeFor[store.FillEntry]() {
			prop["description"] = "ID of the linked odometer observation."
		} else if name == "odometer_reading_id" && (typ == reflect.TypeFor[fuel.Fill]() || typ == reflect.TypeFor[fuel.Purchase]()) {
			prop["description"] = "Non-synthetic reading on this vehicle with no other active fill. Omit when recording a new reading at the pump."
		}
		// A write can explicitly clear a pointer. Reads omit nil fields.
		if direction == requestSchema && field.Type.Kind() == reflect.Pointer {
			prop["type"] = []any{prop["type"], "null"}
			if values, ok := prop["enum"].([]any); ok {
				prop["enum"] = append(values, nil)
			}
		}
		properties[name] = prop
	}
	schema := map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": properties}
	if typ == reflect.TypeFor[work.Request]() || typ == reflect.TypeFor[work.Correction]() {
		// An explicit null clears the phase without requiring an event.
		schema["if"] = map[string]any{"required": []string{"event_phase"}, "properties": map[string]any{"event_phase": map[string]string{"type": "string"}}}
		schema["then"] = map[string]any{"required": []string{"event_id"}, "properties": map[string]any{"event_id": map[string]string{"type": "string"}}}
	}
	if typ == reflect.TypeFor[wheel.Fitment]() {
		constrainFitment(schema)
	}
	if typ == reflect.TypeFor[media.HistoryAttachment]() || typ == reflect.TypeFor[store.AttachmentEntry]() {
		var targets []any
		for _, name := range []string{"vehicle_id", "odometer_reading_id", "fuel_fill_id", "registration_id", "work_record_id", "squawk_id", "measurement_id", "measurement_set_id", "service_schedule_id", "event_id", "logbook_entry_id", "tire_id", "tire_mounting_id", "expense_id"} {
			targets = append(targets, map[string]any{"required": []string{name}, "properties": map[string]any{name: map[string]string{"type": "string"}}})
		}
		schema["oneOf"] = targets
	}
	return schema
}

func actualDateField(typ reflect.Type, name string) bool {
	switch name {
	case "filled_on", "observed_on", "occurred_on", "performed_on", "incurred_on", "issued_on",
		"started_on", "finished_on", "completed_on", "mounted_on", "dismounted_on", "first_in_service_on", "acquired_on":
		return true
	case "retired_on":
		return typ == reflect.TypeFor[wheel.Wheel]() || typ == reflect.TypeFor[wheel.Tire]()
	}
	return false
}

// Describe the JSON representation of each supported type explicitly.
// Walking pgtype structs would expose driver fields absent from the wire.
func propertySchema(t *testing.T, name string, typ reflect.Type, direction schemaDirection) map[string]any {
	t.Helper()
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	var prop map[string]any
	switch typ {
	case reflect.TypeFor[[]byte]():
		if name != "indicator_png" {
			t.Fatalf("define the byte encoding for %s", name)
		}
		prop = map[string]any{"type": "string", "contentEncoding": "base64", "contentMediaType": "image/png"}
	case reflect.TypeFor[account.PendingLink]():
		return map[string]any{"$ref": "#/components/schemas/PendingLink"}
	case reflect.TypeFor[[]account.User]():
		return map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/User"}}
	case reflect.TypeFor[store.Device](), reflect.TypeFor[jsontext.Value](), reflect.TypeFor[[]store.Session](), reflect.TypeFor[[]store.Passkey]():
		return webProperty(typ)
	case reflect.TypeFor[pgtype.UUID]():
		prop = map[string]any{"type": "string", "format": "uuid"}
	case reflect.TypeFor[pgtype.Date]():
		prop = map[string]any{"type": "string", "format": "date"}
	case reflect.TypeFor[time.Time]():
		prop = map[string]any{"type": "string", "format": "date-time", "description": "Exact instant with up to six fractional digits. It must fall on the recorded day in the source zone. Omit for a date-only record."}
	case reflect.TypeFor[pgtype.Numeric]():
		prop = decimalSchema(t, name)
	case reflect.TypeFor[bool]():
		prop = map[string]any{"type": "boolean"}
	case reflect.TypeFor[int]():
		prop = map[string]any{"type": "integer", "minimum": 0}
	case reflect.TypeFor[vehicle.OdometerReading](), reflect.TypeFor[fuel.Meter]():
		prop = objectSchema(t, requestSchema, typ)
	case reflect.TypeFor[int64]():
		prop = map[string]any{"type": "integer", "format": "int64"}
	case reflect.TypeFor[int32]():
		prop = map[string]any{"type": "integer", "format": "int32"}
	case reflect.TypeFor[[]measurement.Reading]():
		prop = map[string]any{"type": "array", "minItems": 1, "items": map[string]string{"$ref": "#/components/schemas/Measurement"}}
	case reflect.TypeFor[[]store.MeasurementEntry]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/MeasurementEntry"}, "maxItems": store.HistoryPageSize}
	case reflect.TypeFor[[]store.MetricEntry]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/MetricEntry"}}
	case reflect.TypeFor[[]vehicle.EventReading]():
		item := "EventReading"
		if direction == requestSchema {
			item = "EventReadingInput"
		}
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/" + item},
			"description": "Explicit links for this vehicle. Include all links to retain on PUT. Date matches are listed separately."}
	case reflect.TypeFor[[]vehicle.EventVehicle]():
		item := "EventVehicle"
		if direction == requestSchema {
			item = "EventVehicleInput"
		}
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/" + item}, "description": "One entry per vehicle. Returned in vehicle ID order."}
	case reflect.TypeFor[[]store.EventEntry]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/EventEntry"}, "maxItems": store.HistoryPageSize}
	case reflect.TypeFor[[]store.LogbookItem]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/LogbookItem"}, "maxItems": store.HistoryPageSize}
	case reflect.TypeFor[[]store.RegistrationEntry]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/RegistrationEntry"}, "maxItems": store.HistoryPageSize}
	case reflect.TypeFor[[]vehicle.RegistrationRenewal]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/RegistrationRenewal"}}
	case reflect.TypeFor[[]store.ActivityEntry]():
		return map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/ActivityEntry"}, "maxItems": store.HistoryPageSize}
	case reflect.TypeFor[[]store.ActivityCount]():
		return map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/ActivityCount"}}
	case reflect.TypeFor[[]store.ReadingEntry]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/ReadingEntry"}, "maxItems": store.HistoryPageSize}
	case reflect.TypeFor[store.Original]():
		prop = map[string]any{"$ref": "#/components/schemas/Original"}
	case reflect.TypeFor[[]store.MediaEntry]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/MediaEntry"}, "maxItems": store.HistoryPageSize}
	case reflect.TypeFor[[]store.AttachmentEntry]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/AttachmentEntry"}, "maxItems": store.HistoryPageSize}
	case reflect.TypeFor[[]store.FillEntry]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/FillEntry"}, "maxItems": store.HistoryPageSize}
	case reflect.TypeFor[int16]():
		prop = map[string]any{"type": "integer", "minimum": math.MinInt16, "maximum": math.MaxInt16}
	case reflect.TypeFor[string]():
		prop = map[string]any{"type": "string"}
	case reflect.TypeFor[[]vehicle.Summary]():
		prop = map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/VehicleSummary"}}
	default:
		prop = wheelListSchema(t, typ)
	}
	switch name {
	case "result_kind":
		prop["enum"] = []any{"numeric", "boolean"}
		prop["description"] = "Fixed for the life of the metric."
	case "qualifier":
		prop["description"] = "Use a comparison such as < with a numeric bound. Supply TR or trace without a value for a trace finding."
	case "coverage_status":
		prop["enum"] = []any{"current", "expired", "upcoming", "unknown", "no_record"}
		prop["description"] = "Current requires a dated term covering today. Unknown means incomplete dates. No_record means no registration on file."
	case "issued_on":
		prop["description"] = "Date of issue, which can precede the effective date."
	case "starts_on":
		prop["description"] = "First effective day. Omit if only the expiration is known."
	case "expires_on":
		prop["description"] = "Last valid day of this term, inclusive."
	case "remind_on":
		prop["description"] = "Optional date to begin reminders. Otherwise use registration_warning_days from /site/settings when set, then the client's lead time."
	case "as_of":
		prop["description"] = "Workshop day in the configured site time zone, or UTC when unset."
	case "current_expires_on":
		prop["description"] = "Last day of the most recently started term covering today."
	case "next_starts_on":
		prop["description"] = "First recorded start after today. Check for a gap after the current term."
	case "renewal_registration_id":
		prop["description"] = "Term supplying the renewal deadline and optional reminder date."
	case "renew_by":
		prop["description"] = "Deadline through confirmed renewals up to a recorded gap. A missing start can extend the deadline without proving coverage. Check coverage_status."
	case "days_until_renewal":
		prop["description"] = "Calendar days to renew_by. Zero means today. Negative means overdue."
	case "added":
		prop["description"] = "Time the original was uploaded."
	case "display_name":
		prop["minLength"] = 1
		prop["description"] = "Include at least one non-space character."
	case "display_color":
		prop["pattern"] = "^#[0-9a-f]{6}$"
		if direction == requestSchema {
			prop["pattern"] = "^#[0-9A-Fa-f]{6}$"
		}
		prop["description"] = "Opaque sRGB color for charts and icons, such as #2764b2. Writes accept either case. Reads use lowercase."
	case "thumbnail_attachment_id":
		prop["description"] = "ID of an active attachment directly on this vehicle. Select a JPEG or PNG up to 2 MiB and 1024 pixels on each side."
	case "thumbnail_media_id":
		prop["description"] = "Download the selected image with GET /media/{thumbnail_media_id}/content. Crop to a square or circle in the client."
	case "odometer_reading":
		if direction == responseSchema {
			prop = map[string]any{"$ref": "#/components/schemas/OdometerReading",
				"description": "Linked observation with its own date, time and unit. Omitted when unlinked."}
		} else {
			prop["description"] = "Optional complete replacement for the linked reading. Include odometer_reading_etag to edit both together."
		}
	case "odometer_reading_etag":
		prop["description"] = "The linked reading’s ETag including its quotes. Required only when editing or moving both records."
	case "odometer":
		prop["description"] = "New observation at the pump. Uses the fill’s vehicle, date, time and zone. Omit when supplying odometer_reading_id."
	case "content_type":
		prop["description"] = "Declared MIME type, such as image/jpeg."
	case "sha256":
		prop["pattern"] = "^[a-f0-9]{64}$"
	case "unit":
		prop["enum"] = []any{"mi", "km"}
	case "volume_unit":
		prop["enum"] = []any{"L", "gal_us", "gal_imperial"}
	case "currency":
		prop["pattern"] = "^[A-Z]{3}$"
		prop["description"] = "Original ISO 4217 code, including historical currencies."
	case "filled_on", "observed_on", "occurred_on", "performed_on":
		prop["description"] = "Local calendar day at the vehicle."
	case "time_zone":
		prop["description"] = "Source IANA name or UTC offset such as -08:00. If omitted, the timestamp offset determines the local date. A nonzero offset is saved here."
	case "partial":
		prop["default"] = false
		prop["description"] = "The tank was left partly full."
	case "fuel_economy_reset":
		prop["default"] = false
		prop["description"] = "Discard the previous fuel economy baseline before this fill."
	case "payment_source":
		prop["description"] = "Label such as cash or a card nickname. Omit account numbers."
	case "odometer_unit":
		prop["enum"] = []any{"mi", "km"}
		prop["description"] = "Expected unit for new odometer readings."
	case "first_in_service_on":
		prop["description"] = "First day in service. This may precede acquisition."
	case "retired_on":
		prop["description"] = "First day outside the active fleet, using the workshop calendar. Must be on or after acquisition."
	case "odometer_in_id", "odometer_out_id":
		prop["description"] = "ID of an existing odometer reading for this vehicle."
	}
	return prop
}

// Describe the stored decimal scale and the input bounds without converting
// the record itself through a floating point representation.
func decimalSchema(t *testing.T, name string) map[string]any {
	t.Helper()
	prop := map[string]any{"type": "number", "multipleOf": 0.0001}
	switch name {
	case "value":
		return map[string]any{"type": "number", "description": "Exact decimal in the original unit. Keep the recorded precision, including zeros."}
	case "known_km", "known_miles", "recorded_total", "fuel_total", "work_total", "registration_total", "expense_total":
		prop["minimum"] = 0
	case "distance_km":
		prop["minimum"], prop["multipleOf"] = 0, 0.0000000001
		prop["description"] = "Distance between ordered readings within the installation period. Omitted when unknown."
	case "volume":
		prop["exclusiveMinimum"], prop["exclusiveMaximum"] = 0, 100000
	case "first_distance", "interval_distance", "first_interval_odometer":
		prop["exclusiveMinimum"], prop["exclusiveMaximum"] = 0, 10000000000
	case "due_odometer":
		prop["description"] = "Absolute target in distance_unit, rounded to four decimal places after conversion."
	case "reading", "cost", "review_odometer", "amount", "distance_owned":
		prop["minimum"], prop["exclusiveMaximum"] = 0, 10000000000
		if name == "cost" {
			prop["description"] = "Total paid in major units of the recorded currency."
		}
	case "latitude", "longitude":
		limit := 90
		if name == "longitude" {
			limit = 180
		}
		prop["minimum"], prop["maximum"], prop["multipleOf"] = -limit, limit, 0.000001
		prop["description"] = "Supply both WGS 84 coordinates together."
	case "temperature_c", "elevation_m", "location_accuracy_m":
		prop["multipleOf"] = 0.01
		switch name {
		case "temperature_c":
			prop["exclusiveMinimum"], prop["exclusiveMaximum"] = -1000, 1000
		case "elevation_m":
			prop["exclusiveMinimum"], prop["exclusiveMaximum"] = -1000000, 1000000
		case "location_accuracy_m":
			prop["minimum"], prop["exclusiveMaximum"] = 0, 1000000
		}
	case "unit_price":
		prop["description"] = "Derived cost per pump unit rounded to four decimal places."
	default:
		t.Fatalf("define decimal precision for %s", name)
	}
	return prop
}

func matchesSchema(content map[string]mediaType, name string) bool {
	if name == "" {
		return content == nil
	}
	typ := "application/json"
	switch name {
	case "MediaUpload":
		typ = "multipart/form-data"
	case "MediaPreview":
		typ = "image/jpeg"
	case "FileContent":
		typ = "application/octet-stream"
	case "SiteImage", "ProfilePicture":
		typ = "image/png"
	}
	return len(content) == 1 && content[typ].Schema.Ref == "#/components/schemas/"+name
}
