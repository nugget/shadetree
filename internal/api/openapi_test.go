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
				Type        any    `json:"type"`
				Format      string `json:"format"`
				Enum        []any  `json:"enum"`
				Description string `json:"description"`
			} `json:"properties"`
		} `json:"schemas"`
		Schemes map[string]struct {
			Type   string `json:"type"`
			Scheme string `json:"scheme"`
		} `json:"securitySchemes"`
		Responses map[string]response `json:"responses"`
	} `json:"components"`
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
	for _, name := range []string{"InternalError", "Unavailable"} {
		header := doc.Components.Responses[name].Headers["X-Request-ID"]
		if !header.Required || header.Example == "" {
			t.Errorf("%s lacks the diagnostic request ID", name)
		}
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
			if routes[pattern].handle == nil {
				t.Fatalf("unexpected route for %s", pattern)
			}
			if routes[pattern].minimum == store.Guest {
				var actual []map[string][]string
				want := append(doc.Security, map[string][]string{})
				if json.Unmarshal(op.Security, &actual) != nil || !reflect.DeepEqual(actual, want) {
					t.Errorf("%s must allow authenticated and anonymous reads", pattern)
				}
			} else if op.Security != nil {
				t.Errorf("%s must inherit authentication requirements", pattern)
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
	post := func(input string) contract {
		codes := []int{409, 413, 415, 422}
		return contract{input: input, requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt", responseHeader: "Location", errors: codes}
	}
	edit := func(input string) contract {
		return contract{input: input, requestHeader: "If-Match", success: "204", errors: []int{404, 412, 413, 415, 422, 428}}
	}
	withdraw := contract{requestHeader: "If-Match", success: "204", errors: []int{404, 412, 428}}
	want, ok := map[string]contract{
		"GET /api/v1/about":                             {success: "200", output: "About"},
		"GET " + usersPath:                              {success: "200", output: "UserList"},
		"POST " + usersPath:                             post("UserProfile"),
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
		"GET " + picturePath:                            get("ProfilePicture"),
		pictureUploadPattern:                            edit("ProfilePicture"),
		"DELETE " + picturePath:                         withdraw,
		"GET " + mePath:                                 {success: "200", output: "Account"},
		"GET " + preferencesPath:                        {success: "200", output: "Preferences", responseHeader: "ETag"},
		"PATCH " + preferencesPath:                      {input: "PreferencePatch", requestHeader: "If-Match", success: "204", errors: []int{412, 413, 415, 422, 428}},

		"GET " + wheelSetsPath:                           {success: "200", output: "WheelSets"},
		"POST " + wheelSetsPath:                          post("WheelSetInput"),
		"GET " + wheelSetsPath + "/{id}":                 get("WheelSet"),
		"PUT " + wheelSetsPath + "/{id}":                 edit("WheelSetInput"),
		"DELETE " + wheelSetsPath + "/{id}":              {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + wheelsPath:                              {success: "200", output: "Wheels"},
		"POST " + wheelsPath:                             post("WheelInput"),
		"GET " + wheelsPath + "/{id}":                    get("Wheel"),
		"PUT " + wheelsPath + "/{id}":                    edit("WheelInput"),
		"DELETE " + wheelsPath + "/{id}":                 {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + tiresPath:                               {success: "200", output: "Tires"},
		"POST " + tiresPath:                              post("TireInput"),
		"GET " + tiresPath + "/{id}":                     get("Tire"),
		"PUT " + tiresPath + "/{id}":                     edit("TireInput"),
		"DELETE " + tiresPath + "/{id}":                  {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + mountingsPath:                           {success: "200", output: "TireMountings"},
		"POST " + mountingsPath:                          post("TireMountingInput"),
		"GET " + mountingsPath + "/{id}":                 get("TireMounting"),
		"PUT " + mountingsPath + "/{id}":                 edit("TireMountingInput"),
		"DELETE " + mountingsPath + "/{id}":              {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"POST " + changesPath:                            post("WheelChangeInput"),
		"GET " + changesPath + "/{id}":                   get("WheelChange"),
		"PUT " + changesPath + "/{id}":                   edit("WheelChangeInput"),
		"DELETE " + changesPath + "/{id}":                {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + fleetPath + "/{id}/wheel-equipment":     get("WheelEquipment"),
		"POST " + fleetPath + "/{id}/wheel-equipment":    {input: "WheelOperation", requestHeader: "Idempotency-Key", success: "204", errors: []int{404, 409, 412, 413, 415, 422, 428}},
		"GET " + fleetPath + "/{id}/wheel-changes":       {success: "200", output: "WheelChangeHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/wheel-installations": {success: "200", output: "InstallationHistory", errors: []int{404}},
		"GET " + tiresPath + "/{id}/measurement-sets":    {success: "200", output: "MeasurementHistory", errors: []int{404}},
		"GET " + tiresPath + "/{id}/media-attachments":   {success: "200", output: "AttachmentHistory", errors: []int{404}},
		"GET " + mileagePath:                             {success: "200", output: "TireMileageList"},

		"GET " + fleetPath + "/{id}/events":             {success: "200", output: "EventHistory", errors: []int{404}},
		"GET " + eventsPath:                             {success: "200", output: "EventHistory"},
		"POST " + eventsPath:                            post("EventInput"),
		"GET " + eventsPath + "/{id}":                   get("Event"),
		"PUT " + eventsPath + "/{id}":                   edit("EventReplacement"),
		"GET " + eventsPath + "/{id}/media-attachments": {success: "200", output: "AttachmentHistory", errors: []int{404}},
		"DELETE " + eventsPath + "/{id}":                {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + eventsPath + "/{id}/odometer-readings": {success: "200", output: "ReadingHistory", errors: []int{404}},
		"GET " + eventsPath + "/{id}/fuel-fills":        {success: "200", output: "FillHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/expenses":           {success: "200", output: "ExpenseHistory", errors: []int{404}},
		"POST " + expensePath:                           post("ExpenseInput"),
		"GET " + expensePath + "/{id}":                  get("Expense"),
		"PUT " + expensePath + "/{id}":                  edit("ExpenseInput"),
		"PATCH " + expensePath + "/{id}":                edit("HistoryReassignment"),
		"DELETE " + expensePath + "/{id}":               withdraw,
		"GET " + fleetPath + "/{id}/logbook-entries":    {success: "200", output: "LogbookHistory", errors: []int{404}},
		"POST " + logbookPath:                           post("LogbookInput"),
		"GET " + logbookPath + "/{id}":                  get("LogbookEntry"),
		"PUT " + logbookPath + "/{id}":                  edit("LogbookInput"),
		"PATCH " + logbookPath + "/{id}":                edit("HistoryReassignment"),
		"DELETE " + logbookPath + "/{id}":               withdraw,

		"GET " + metricsPath:                                 {success: "200", output: "MetricDirectory"},
		"GET " + metricsPath + "/{id}":                       get("Metric"),
		"POST " + metricsPath:                                post("Metric"),
		"PUT " + metricsPath + "/{id}":                       edit("Metric"),
		"DELETE " + metricsPath + "/{id}":                    withdraw,
		"GET " + fleetPath + "/{id}/def-reports":             {success: "200", output: "DEFHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/measurement-sets":        {success: "200", output: "MeasurementHistory", errors: []int{404}},
		"GET " + setsPath + "/{id}":                          get("MeasurementSet"),
		"POST " + setsPath:                                   post("NewMeasurementSet"),
		"PUT " + setsPath + "/{id}":                          edit("MeasurementReplacement"),
		"PATCH " + setsPath + "/{id}":                        edit("MeasurementReassignment"),
		"DELETE " + setsPath + "/{id}":                       withdraw,
		"DELETE " + setsPath + "/{id}/readings/{reading_id}": {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},

		"GET " + remindersPath:                         {success: "200", output: "ServiceReminders"},
		"GET " + fleetPath + "/{id}/service-schedules": {success: "200", output: "ScheduleHistory", errors: []int{404}},
		"POST " + schedulesPath:                        post("ScheduleInput"),
		"GET " + schedulesPath + "/{id}":               get("ServiceSchedule"),
		"PUT " + schedulesPath + "/{id}":               edit("ScheduleInput"),
		"DELETE " + schedulesPath + "/{id}":            {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + servicesPath:                          {success: "200", output: "ServiceDirectory"},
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
		"GET " + fleetPath + "/{id}/open-work-records": {success: "200", output: "WorkHistory", errors: []int{404}},
		"GET " + workPath + "/{id}/journal":            {success: "200", output: "JournalHistory", errors: []int{404}},
		"POST " + workPath + "/{id}/odometer-readings": {input: "WorkCheckpoint", requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt", responseHeader: "Location", errors: []int{404, 409, 412, 413, 415, 422, 428}},
		"POST " + updatePath:                           post("WorkUpdateInput"),
		"GET " + updatePath + "/{id}":                  get("WorkUpdate"),
		"PUT " + updatePath + "/{id}":                  edit("WorkUpdateInput"),
		"DELETE " + updatePath + "/{id}":               withdraw,
		"GET " + workPath + "/{id}/media-attachments":  {success: "200", output: "AttachmentHistory", errors: []int{404}},
		"GET " + workPath + "/{id}/measurement-sets":   {success: "200", output: "MeasurementHistory", errors: []int{404}},
		"GET " + workPath + "/{id}/squawks":            {success: "200", output: "SquawkHistory", errors: []int{404}},
		"GET " + workPath + "/{id}/wheel-changes":      {success: "200", output: "WheelChangeHistory", errors: []int{404}},
		"GET " + workPath + "/{id}/tire-mountings":     {success: "200", output: "MountingHistory", errors: []int{404}},
		"GET " + workPath + "/{id}":                    get("WorkRecord"),
		"GET " + squawkPath + "/{id}":                  get("SquawkDetail"),
		"POST " + servicesPath:                         post("Service"),
		"POST " + shopsPath:                            post("Workshop"),
		"POST " + workPath:                             post("WorkInput"),
		"POST " + squawkPath:                           post("NewSquawk"),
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
			responseHeader: "Location", errors: []int{409, 413, 415, 422},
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
		"DELETE " + fillPath + "/{id}":         {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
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
			responseHeader: "Location", errors: []int{409, 413, 415, 422},
		},
		"POST " + fillPath: {
			input: "NewFill", requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt",
			responseHeader: "Location", errors: []int{409, 413, 415, 422},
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
			input: "AttachmentInput", requestHeader: "Idempotency-Key", success: "201", output: "RecordReceipt", responseHeader: "Location", errors: []int{409, 413, 415, 422},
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
	hasOffset, hasStatus, hasLamp := false, false, false
	var pairOption, readingTag bool
	var projection map[string]bool
	if want.output == "ServiceReminders" {
		projection = map[string]bool{"months": true, "distance": true, "unit": true, "vehicle_id": true}
	}
	for _, p := range op.Parameters {
		if projection[p.Name] && p.In == "query" && !p.Required && p.Example != nil {
			delete(projection, p.Name)
			continue
		}
		if op.ID == "withdrawFill" && !p.Required {
			if p.In == "query" && p.Name == "withdraw_odometer" && p.Example == true {
				pairOption = true
				continue
			}
			if p.In == "header" && p.Name == "If-Match-Odometer" && op.example(p.In, p.Name) != "" {
				readingTag = true
				continue
			}
		}
		if p.In == "query" && p.Name == "lamp" && !p.Required && p.Example == "oil" {
			hasLamp = true
			continue
		}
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
	if len(projection) != 0 {
		t.Errorf("missing optional projection parameters with examples: %v", projection)
	}
	if strings.Contains(pattern, "{reading_id}") != (op.example("path", "reading_id") != "") ||
		strings.Contains(pattern, "{link_id}") != (op.example("path", "link_id") != "") ||
		hasLamp != (want.output == "CreditHistory") || hasStatus != (want.output == "Fleet") ||
		hasOffset != (strings.HasSuffix(want.output, "History") || want.output == "MediaList") ||
		strings.Contains(pattern, "{id}") != (op.example("path", "id") != "") ||
		(want.requestHeader != "" && op.example("header", want.requestHeader) == "") {
		t.Errorf("%s has incorrect path or header parameters", pattern)
	}
	if (want.input == "WheelOperation" || want.input == "WorkCheckpoint") && op.example("header", "If-Match") == "" {
		t.Errorf("missing If-Match version for %s", pattern)
	}
	if op.RequestBody.Required != (want.input != "") || !matchesSchema(op.RequestBody.Content, want.input) {
		t.Errorf("%s has the wrong request body", pattern)
	}
	result := op.Responses[want.success]
	if pattern == "DELETE "+fillPath+"/{id}" && (!pairOption || !readingTag || result.Headers["Retained-Odometer-Reading-ID"].Example == "") {
		t.Error("missing paired withdrawal parameters or retained reading header")
	}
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
