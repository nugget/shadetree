package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

type mediaType struct {
	Schema struct {
		Ref string `json:"$ref"`
	} `json:"schema"`
	Example jsontext.Value `json:"example"`
}

type response struct {
	Ref         string `json:"$ref"`
	Description string `json:"description"`
	Headers     map[string]struct {
		Required bool   `json:"required"`
		Example  string `json:"example"`
	} `json:"headers"`
	Content map[string]mediaType `json:"content"`
}

type operation struct {
	Minimum     store.Role     `json:"x-shadetree-minimum-role"`
	Description string         `json:"description"`
	ID          string         `json:"operationId"`
	Security    jsontext.Value `json:"security"`
	Parameters  []struct {
		In       string `json:"in"`
		Name     string `json:"name"`
		Required bool   `json:"required"`
		Example  any    `json:"example"`
		Schema   struct {
			Default any   `json:"default"`
			Enum    []any `json:"enum"`
		} `json:"schema"`
	} `json:"parameters"`
	RequestBody struct {
		Required bool                 `json:"required"`
		Content  map[string]mediaType `json:"content"`
	} `json:"requestBody"`
	Responses map[string]response `json:"responses"`
}

type referenceDoc struct {
	Version string `json:"openapi"`
	Servers []struct {
		URL string `json:"url"`
	} `json:"servers"`
	Security   []map[string][]string           `json:"security"`
	Paths      map[string]map[string]operation `json:"paths"`
	Components struct {
		Schemas map[string]struct {
			Properties map[string]struct {
				Type   any    `json:"type"`
				Format string `json:"format"`
				Enum   []any  `json:"enum"`
			} `json:"properties"`
		} `json:"schemas"`
		Schemes map[string]struct {
			Type   string `json:"type"`
			Scheme string `json:"scheme"`
		} `json:"securitySchemes"`
		Responses map[string]response `json:"responses"`
	} `json:"components"`
}

func TestOpenAPINullability(t *testing.T) {
	t.Parallel()
	schemas := readReference(t).Components.Schemas
	textOrNull := []any{"string", "null"}
	unitsOrNull := []any{"mi", "km", nil}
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
		{"Preferences", "vehicle_order", "array", "", nil},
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
		{"NewVehicle", "make", textOrNull, "", nil},
		{"NewVehicle", "model_year", []any{"integer", "null"}, "", nil},
		{"NewVehicle", "acquired_on", textOrNull, "date", nil},
		{"NewVehicle", "odometer_unit", textOrNull, "", unitsOrNull},
		{"NewVehicle", "display_color", textOrNull, "", nil},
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

func readReference(t *testing.T) referenceDoc {
	t.Helper()
	var doc referenceDoc
	if err := json.Unmarshal([]byte(openAPI), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestOpenAPIContract(t *testing.T) {
	t.Parallel()
	doc := readReference(t)
	if !strings.HasPrefix(doc.Version, "3.1.") || len(doc.Servers) != 1 || doc.Servers[0].URL != "/api/v1" {
		t.Fatal("expected an OpenAPI 3.1 document on the current origin")
	}
	auth := doc.Components.Schemes["bearer"]
	if auth.Type != "http" || auth.Scheme != "bearer" || len(doc.Security) != 2 || doc.Security[0]["bearer"] == nil || doc.Security[1]["session"] == nil || doc.Security[1]["sessionID"] == nil {
		t.Fatal("expected bearer or explicit session authentication")
	}
	routes := server{}.archiveRoutes()
	web := server{}.webRoutes()
	public := server{}.publicRoutes()
	ids := map[string]bool{}
	for path, methods := range doc.Paths {
		for method, op := range methods {
			pattern := strings.ToUpper(method) + " " + doc.Servers[0].URL + path
			if op.ID == "" || ids[op.ID] {
				t.Fatalf("missing or duplicate operation ID for %s", pattern)
			}
			ids[op.ID] = true
			if public[pattern] != nil {
				checkPublicOperation(t, pattern, op)
				delete(public, pattern)
				continue
			}
			route, browser := web[pattern]
			challenge := `Bearer realm="shadetree"`
			if browser {
				challenge = `ShadetreeBrowser realm="shadetree"`
			}
			ref := strings.TrimPrefix(op.Responses["401"].Ref, "#/components/responses/")
			header := doc.Components.Responses[ref].Headers["WWW-Authenticate"]
			if !header.Required || header.Example != challenge {
				t.Errorf("incorrect authentication challenge for %s", pattern)
			}
			if browser {
				checkWebOperation(t, pattern, route, op)
				delete(web, pattern)
				continue
			}
			if routes[pattern].handle == nil || op.Security != nil {
				t.Fatalf("unexpected route, operation ID or security override for %s", pattern)
			}
			if routes[pattern].minimum != op.Minimum || !strings.HasSuffix(op.Description, roleNote(op.Minimum)) {
				t.Errorf("refresh the role for %s with just openapi", pattern)
			}
			delete(routes, pattern)
			checkOperation(t, doc, pattern, op)
		}
	}
	for pattern := range public {
		t.Errorf("missing public operation for %s", pattern)
	}
	for pattern := range web {
		t.Errorf("missing browser operation for %s", pattern)
	}
	for pattern := range routes {
		t.Errorf("missing OpenAPI operation for %s", pattern)
	}
}

func checkOperation(t *testing.T, doc referenceDoc, pattern string, op operation) {
	t.Helper()
	// Check the request and response details that a client must get right.
	type contract struct {
		input, requestHeader            string
		success, output, responseHeader string
		errors                          []int
	}
	get := func(output string) contract {
		return contract{success: "200", output: output, responseHeader: "ETag", errors: []int{404}}
	}
	post := func(input string, links bool) contract {
		codes := []int{409, 413, 415, 422}
		if links {
			codes = append(codes, 404)
		}
		return contract{input: input, requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt", responseHeader: "Location", errors: codes}
	}
	edit := func(input string) contract {
		return contract{input: input, requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428}}
	}
	withdraw := contract{requestHeader: "If-Match", success: "204", errors: []int{404, 412, 428}}
	want, ok := map[string]contract{
		"GET " + usersPath:                              {success: "200", output: "UserList"},
		"POST " + usersPath:                             post("UserProfile", false),
		"GET " + usersPath + "/{id}":                    get("User"),
		"PUT " + usersPath + "/{id}":                    {input: "UserProfile", requestHeader: "If-Match", success: "204", errors: []int{404, 409, 412, 413, 415, 422, 428}},
		"DELETE " + usersPath + "/{id}":                 {requestHeader: "If-Match", success: "204", errors: []int{404, 409, 412, 428}},
		"POST " + usersPath + "/{id}/enable":            {requestHeader: "If-Match", success: "204", errors: []int{404, 409, 412, 428}},
		"POST " + usersPath + "/{id}/invite":            {requestHeader: "If-Match", success: "200", output: "ProvisionedLink", errors: []int{404, 409, 412, 428}},
		"DELETE " + usersPath + "/{id}/links/{link_id}": withdraw,
		"GET " + settingsPath:                           {success: "200", output: "SiteSettings", responseHeader: "ETag"},
		"PATCH " + settingsPath:                         {input: "SitePatch", requestHeader: "If-Match", success: "204", errors: []int{412, 413, 415, 422, 428}},
		"PUT " + imagePath + "{asset}":                  edit("SiteImage"),
		"DELETE " + imagePath + "{asset}":               withdraw,
		"GET " + picturePath:                            {success: "200", output: "ProfilePicture", responseHeader: "ETag"},
		"GET /api/v1/users/{id}/picture":                get("ProfilePicture"),
		pictureUploadPattern:                            {input: "ProfilePicture", requestHeader: "If-Match", success: "204", errors: []int{412, 413, 415, 422, 428}},
		"DELETE " + picturePath:                         {requestHeader: "If-Match", success: "204", errors: []int{412, 428}},
		"GET " + mePath:                                 {success: "200", output: "Account"},
		"GET " + preferencesPath:                        {success: "200", output: "Preferences", responseHeader: "ETag"},
		"PATCH " + preferencesPath:                      {input: "PreferencePatch", requestHeader: "If-Match", success: "204", errors: []int{412, 413, 415, 422, 428}},

		"GET " + wheelSetsPath:                           {success: "200", output: "WheelSets"},
		"POST " + wheelSetsPath:                          post("WheelSetInput", true),
		"GET " + wheelSetsPath + "/{id}":                 get("WheelSet"),
		"PUT " + wheelSetsPath + "/{id}":                 edit("WheelSetInput"),
		"DELETE " + wheelSetsPath + "/{id}":              {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + wheelsPath:                              {success: "200", output: "Wheels"},
		"POST " + wheelsPath:                             post("WheelInput", true),
		"GET " + wheelsPath + "/{id}":                    get("Wheel"),
		"PUT " + wheelsPath + "/{id}":                    edit("WheelInput"),
		"DELETE " + wheelsPath + "/{id}":                 {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + tiresPath:                               {success: "200", output: "Tires"},
		"POST " + tiresPath:                              post("TireInput", false),
		"GET " + tiresPath + "/{id}":                     get("Tire"),
		"PUT " + tiresPath + "/{id}":                     edit("TireInput"),
		"DELETE " + tiresPath + "/{id}":                  {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + mountingsPath:                           {success: "200", output: "TireMountings"},
		"POST " + mountingsPath:                          post("TireMountingInput", true),
		"GET " + mountingsPath + "/{id}":                 get("TireMounting"),
		"PUT " + mountingsPath + "/{id}":                 edit("TireMountingInput"),
		"DELETE " + mountingsPath + "/{id}":              {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"POST " + changesPath:                            post("WheelChangeInput", true),
		"GET " + changesPath + "/{id}":                   get("WheelChange"),
		"PUT " + changesPath + "/{id}":                   edit("WheelChangeInput"),
		"DELETE " + changesPath + "/{id}":                {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + fleetPath + "/{id}/wheel-changes":       {success: "200", output: "WheelChangeHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/wheel-installations": {success: "200", output: "InstallationHistory", errors: []int{404}},
		"GET " + tiresPath + "/{id}/media-attachments":   {success: "200", output: "AttachmentHistory", errors: []int{404}},
		"GET " + mileagePath:                             {success: "200", output: "TireMileageList"},

		"GET " + fleetPath + "/{id}/events":          {success: "200", output: "EventHistory", errors: []int{404}},
		"POST " + eventsPath:                         post("EventInput", true),
		"GET " + eventsPath + "/{id}":                get("Event"),
		"PUT " + eventsPath + "/{id}":                edit("EventInput"),
		"PATCH " + eventsPath + "/{id}":              edit("HistoryReassignment"),
		"DELETE " + eventsPath + "/{id}":             {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + eventsPath + "/{id}/fuel-fills":     {success: "200", output: "FillHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/expenses":        {success: "200", output: "ExpenseHistory", errors: []int{404}},
		"POST " + expensePath:                        post("ExpenseInput", true),
		"GET " + expensePath + "/{id}":               get("Expense"),
		"PUT " + expensePath + "/{id}":               edit("ExpenseInput"),
		"PATCH " + expensePath + "/{id}":             edit("HistoryReassignment"),
		"DELETE " + expensePath + "/{id}":            withdraw,
		"GET " + fleetPath + "/{id}/logbook-entries": {success: "200", output: "LogbookHistory", errors: []int{404}},
		"POST " + logbookPath:                        post("LogbookInput", true),
		"GET " + logbookPath + "/{id}":               get("LogbookEntry"),
		"PUT " + logbookPath + "/{id}":               edit("LogbookInput"),
		"PATCH " + logbookPath + "/{id}":             edit("HistoryReassignment"),
		"DELETE " + logbookPath + "/{id}":            withdraw,

		"GET " + metricsPath:                                 {success: "200", output: "MetricDirectory"},
		"GET " + metricsPath + "/{id}":                       get("Metric"),
		"POST " + metricsPath:                                post("Metric", false),
		"PUT " + metricsPath + "/{id}":                       edit("Metric"),
		"DELETE " + metricsPath + "/{id}":                    withdraw,
		"GET " + fleetPath + "/{id}/measurement-sets":        {success: "200", output: "MeasurementHistory", errors: []int{404}},
		"GET " + setsPath + "/{id}":                          get("MeasurementSet"),
		"POST " + setsPath:                                   post("NewMeasurementSet", true),
		"PUT " + setsPath + "/{id}":                          edit("MeasurementReplacement"),
		"PATCH " + setsPath + "/{id}":                        edit("MeasurementReassignment"),
		"DELETE " + setsPath + "/{id}":                       withdraw,
		"DELETE " + setsPath + "/{id}/readings/{reading_id}": {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},

		"GET " + remindersPath:                         {success: "200", output: "ServiceReminders"},
		"GET " + fleetPath + "/{id}/service-schedules": {success: "200", output: "ScheduleHistory", errors: []int{404}},
		"POST " + schedulesPath:                        post("ScheduleInput", true),
		"GET " + schedulesPath + "/{id}":               get("ServiceSchedule"),
		"PUT " + schedulesPath + "/{id}":               edit("ScheduleInput"),
		"DELETE " + schedulesPath + "/{id}":            {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + servicesPath:                          {success: "200", output: "Directory"},
		"GET " + shopsPath:                             {success: "200", output: "Directory"},
		"GET " + crewPath:                              {success: "200", output: "Directory"},
		"GET " + squawkPath:                            {success: "200", output: "SquawkQueue"},
		"GET " + fleetPath + "/{id}/overview":          {success: "200", output: "VehicleOverview", errors: []int{404}},
		"GET " + fleetPath + "/{id}/activity":          {success: "200", output: "ActivityHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/work-records":      {success: "200", output: "WorkHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/squawks":           {success: "200", output: "SquawkHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/work-costs":        {success: "200", output: "WorkCostHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/service-credits":   {success: "200", output: "CreditHistory", errors: []int{404}},
		"GET " + servicesPath + "/{id}":                get("Service"),
		"GET " + shopsPath + "/{id}":                   get("Workshop"),
		"GET " + workPath + "/{id}":                    get("WorkRecord"),
		"GET " + squawkPath + "/{id}":                  get("SquawkDetail"),
		"POST " + servicesPath:                         post("Service", false),
		"POST " + shopsPath:                            post("Workshop", false),
		"POST " + workPath:                             post("WorkInput", true),
		"POST " + squawkPath:                           post("NewSquawk", true),
		"PUT " + servicesPath + "/{id}":                edit("Service"),
		"PUT " + shopsPath + "/{id}":                   edit("Workshop"),
		"PUT " + workPath + "/{id}":                    edit("WorkInput"),
		"PUT " + squawkPath + "/{id}":                  edit("SquawkCorrection"),
		"PATCH " + workPath + "/{id}":                  edit("WorkReassignment"),
		"PATCH " + squawkPath + "/{id}":                edit("SquawkDecision"),
		"DELETE " + servicesPath + "/{id}":             withdraw,
		"DELETE " + shopsPath + "/{id}":                withdraw,
		"DELETE " + workPath + "/{id}":                 {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"DELETE " + squawkPath + "/{id}":               {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + renewalPath:                           {success: "200", output: "RegistrationRenewals"},
		"GET " + fleetPath + "/{id}/registrations":     {success: "200", output: "RegistrationHistory", errors: []int{404}},
		"GET " + registrationPath + "/{id}":            {success: "200", output: "Registration", responseHeader: "ETag", errors: []int{404}},
		"POST " + registrationPath: {
			input: "RegistrationInput", requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt",
			responseHeader: "Location", errors: []int{404, 409, 413, 415, 422},
		},
		"PUT " + registrationPath + "/{id}": {
			input: "RegistrationInput", requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428},
		},
		"PATCH " + registrationPath + "/{id}": {
			input: "RegistrationReassignment", requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428},
		},
		"DELETE " + registrationPath + "/{id}": withdraw,
		"GET " + mediaPath:                     {success: "200", output: "MediaList"},
		"DELETE " + readingPath + "/{id}":      {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"DELETE " + fillPath + "/{id}":         withdraw,
		"DELETE " + mediaPath + "/{id}":        withdraw,
		"DELETE " + attachmentPath + "/{id}":   withdraw,
		"GET " + fleetPath: {
			success: "200", output: "Fleet",
		},
		"POST " + fleetPath: {
			input: "NewVehicle", requestHeader: "Idempotency-Key",
			success: "201", output: "VehicleReceipt", responseHeader: "Location",
			errors: []int{409, 413, 415, 422},
		},
		"GET " + fleetPath + "/{id}": {
			success: "200", output: "Vehicle", responseHeader: "ETag",
			errors: []int{404},
		},
		"PUT " + fleetPath + "/{id}": {
			input: "VehicleReplacement", requestHeader: "If-Match", success: "204",
			errors: []int{404, 412, 413, 415, 422, 428},
		},
		"GET " + fleetPath + "/{id}/odometer-readings": {success: "200", output: "ReadingHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/fuel-fills":        {success: "200", output: "FillHistory", errors: []int{404}},
		"GET " + fillPath + "/{id}/media-attachments":  {success: "200", output: "AttachmentHistory", errors: []int{404}},
		"POST " + readingPath: {
			input: "ReadingInput", requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt",
			responseHeader: "Location", errors: []int{404, 409, 413, 415, 422},
		},
		"POST " + fillPath: {
			input: "NewFill", requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt",
			responseHeader: "Location", errors: []int{404, 409, 413, 415, 422},
		},
		"POST " + mediaPath: {
			input: "MediaUpload", requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt", responseHeader: "Location", errors: []int{409, 413, 415, 422},
		},
		"GET " + mediaPath + "/{id}":                   {success: "200", output: "Original", responseHeader: "ETag", errors: []int{404}},
		"PUT " + mediaPath + "/{id}":                   {input: "MediaMetadata", requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428}},
		thumbnailPattern:                               {success: "200", output: "MediaPreview", errors: []int{404}},
		previewPattern:                                 {success: "200", output: "MediaPreview", errors: []int{404}},
		"GET " + mediaPath + "/{id}/content":           {success: "200", output: "FileContent", responseHeader: "Content-Disposition", errors: []int{404}},
		"GET " + fleetPath + "/{id}/media-attachments": {success: "200", output: "AttachmentHistory", errors: []int{404}},
		"POST " + attachmentPath: {
			input: "AttachmentInput", requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt", responseHeader: "Location", errors: []int{404, 409, 413, 415, 422},
		},
		"GET " + attachmentPath + "/{id}": {success: "200", output: "Attachment", responseHeader: "ETag", errors: []int{404}},
		"PUT " + attachmentPath + "/{id}": {input: "AttachmentInput", requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428}},
		"GET " + readingPath + "/{id}":    {success: "200", output: "OdometerReading", responseHeader: "ETag", errors: []int{404}},
		"GET " + fillPath + "/{id}":       {success: "200", output: "FuelFill", responseHeader: "ETag", errors: []int{404}},
		"PATCH " + readingPath + "/{id}": {
			input: "ReadingReassignment", requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428},
		},
		"PATCH " + fillPath + "/{id}": {
			input: "FillReassignment", requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428},
		},
		"PUT " + readingPath + "/{id}": {
			input: "ReadingInput", requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428},
		},
		"PUT " + fillPath + "/{id}": {
			input: "FillReplacement", requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428},
		},
	}[pattern]
	if !ok {
		t.Fatalf("add contract checks for %s", pattern)
	}
	hasOffset, hasStatus := false, false
	for _, p := range op.Parameters {
		if want.output == "ActivityHistory" && p.In == "query" && !p.Required && (p.Name == "year" || p.Name == "kind" || p.Name == "sort") {
			continue
		}
		if pattern == previewPattern && p.In == "query" && !p.Required && (p.Name == "page" || p.Name == "size") {
			continue
		}
		if p.In == "query" && p.Name == "status" && !p.Required && p.Example == "active" &&
			p.Schema.Default == "active" && reflect.DeepEqual(p.Schema.Enum, []any{"active", "retired", "all"}) {
			hasStatus = true
			continue
		}
		if p.In == "query" && p.Name == "offset" && !p.Required && p.Example == float64(0) {
			hasOffset = true
			continue
		}
		if !p.Required || p.Example == "" || p.Example == nil {
			t.Errorf("%s needs a required %s with an example", pattern, p.Name)
		}
	}
	if strings.Contains(pattern, "{reading_id}") != (op.example("path", "reading_id") != "") ||
		strings.Contains(pattern, "{link_id}") != (op.example("path", "link_id") != "") ||
		hasStatus != (want.output == "Fleet") || hasOffset != (strings.HasSuffix(want.output, "History") || want.output == "MediaList") ||
		strings.Contains(pattern, "{id}") != (op.example("path", "id") != "") ||
		(want.requestHeader != "" && op.example("header", want.requestHeader) == "") {
		t.Errorf("%s has incorrect path or header parameters", pattern)
	}
	if op.RequestBody.Required != (want.input != "") || !matchesSchema(op.RequestBody.Content, want.input) {
		t.Errorf("%s has the wrong request body", pattern)
	}
	result := op.Responses[want.success]
	if result.Description == "" || !matchesSchema(result.Content, want.output) {
		t.Errorf("incorrect %s response for %s", want.success, pattern)
	}
	if want.responseHeader != "" && !result.Headers[want.responseHeader].Required {
		t.Errorf("missing %s header on %s", want.responseHeader, pattern)
	}
	statuses := append([]int{400, 401, 500, 503}, want.errors...)
	minimum := expectedMinimum(pattern, want.input)
	statuses = append(statuses, http.StatusForbidden)
	if op.Minimum != minimum {
		t.Errorf("%s minimum role is %q, want %q", pattern, op.Minimum, minimum)
	}
	extra := pictureResponses(t, pattern, op)
	if want.output == "MediaPreview" {
		extra++
		if empty := op.Responses["204"]; empty.Description == "" || empty.Content != nil {
			t.Errorf("missing empty preview for %s", pattern)
		}
	}
	if len(op.Responses) != len(statuses)+1+extra {
		t.Errorf("unexpected response count for %s", pattern)
	}
	for _, status := range statuses {
		ref := op.Responses[strconv.Itoa(status)].Ref
		r := doc.Components.Responses[strings.TrimPrefix(ref, "#/components/responses/")]
		media := r.Content["application/json"]
		var example errorResponse
		if !strings.HasPrefix(ref, "#/components/responses/") || !matchesSchema(r.Content, "Error") ||
			json.Unmarshal(media.Example, &example) != nil || example.Error != http.StatusText(status) || (status == 422 && example.Detail == "") {
			t.Errorf("%s has an invalid %d response", pattern, status)
		}
	}
}
