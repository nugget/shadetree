package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/fuel"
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
		Required bool `json:"required"`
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
			Default any      `json:"default"`
			Enum    []string `json:"enum"`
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
		{"RegistrationInput", "starts_on", textOrNull, "date", nil},
		{"Registration", "expires_on", "string", "date", nil},
		{"RegistrationRenewal", "days_until_renewal", "integer", "int32", nil},
		{"AttachmentInput", "registration_id", textOrNull, "uuid", nil},
		{"ReadingInput", "observed_at", textOrNull, "date-time", nil},
		{"ReadingInput", "unit", "string", "", []any{"mi", "km"}},
		{"NewFill", "card_present", []any{"boolean", "null"}, "", nil},
		{"NewFill", "odometer", []any{"object", "null"}, "", nil},
		{"NewFill", "cost", []any{"number", "null"}, "", nil},
		{"FillReplacement", "odometer_reading_id", textOrNull, "uuid", nil},
		{"FuelFill", "volume", "number", "", nil},
		{"FillEntry", "unit_price", "number", "", nil},
		{"NewVehicle", "make", textOrNull, "", nil},
		{"NewVehicle", "model_year", []any{"integer", "null"}, "", nil},
		{"NewVehicle", "acquired_on", textOrNull, "date", nil},
		{"NewVehicle", "odometer_unit", textOrNull, "", unitsOrNull},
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
	for _, name := range []string{"odometer_in_id", "odometer_out_id"} {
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
	if auth.Type != "http" || auth.Scheme != "bearer" || len(doc.Security) != 1 || doc.Security[0]["bearer"] == nil {
		t.Fatal("expected bearer authentication for all operations")
	}
	routes := server{}.archiveRoutes()
	ids := map[string]bool{}
	for path, methods := range doc.Paths {
		for method, op := range methods {
			pattern := strings.ToUpper(method) + " " + doc.Servers[0].URL + path
			if routes[pattern].handle == nil || op.ID == "" || ids[op.ID] || op.Security != nil {
				t.Fatalf("unexpected route, operation ID or security override for %s", pattern)
			}
			if routes[pattern].minimum != op.Minimum || !strings.HasSuffix(op.Description, roleNote(op.Minimum)) {
				t.Errorf("refresh the role for %s with just openapi", pattern)
			}
			delete(routes, pattern)
			ids[op.ID] = true
			checkOperation(t, doc, pattern, op)
		}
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
		"GET " + servicesPath:                        {success: "200", output: "Directory"},
		"GET " + shopsPath:                           {success: "200", output: "Directory"},
		"GET " + crewPath:                            {success: "200", output: "Directory"},
		"GET " + squawkPath:                          {success: "200", output: "SquawkQueue"},
		"GET " + fleetPath + "/{id}/work-records":    {success: "200", output: "WorkHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/squawks":         {success: "200", output: "SquawkHistory", errors: []int{404}},
		"GET " + fleetPath + "/{id}/service-credits": {success: "200", output: "CreditHistory", errors: []int{404}},
		"GET " + servicesPath + "/{id}":              get("Service"),
		"GET " + shopsPath + "/{id}":                 get("Workshop"),
		"GET " + workPath + "/{id}":                  get("WorkRecord"),
		"GET " + squawkPath + "/{id}":                get("SquawkDetail"),
		"POST " + servicesPath:                       post("Service", false),
		"POST " + shopsPath:                          post("Workshop", false),
		"POST " + workPath:                           post("WorkInput", true),
		"POST " + squawkPath:                         post("NewSquawk", true),
		"PUT " + servicesPath + "/{id}":              edit("Service"),
		"PUT " + shopsPath + "/{id}":                 edit("Workshop"),
		"PUT " + workPath + "/{id}":                  edit("WorkInput"),
		"PUT " + squawkPath + "/{id}":                edit("SquawkCorrection"),
		"PATCH " + workPath + "/{id}":                edit("WorkReassignment"),
		"PATCH " + squawkPath + "/{id}":              edit("SquawkDecision"),
		"DELETE " + servicesPath + "/{id}":           withdraw,
		"DELETE " + shopsPath + "/{id}":              withdraw,
		"DELETE " + workPath + "/{id}":               {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"DELETE " + squawkPath + "/{id}":             {requestHeader: "If-Match", success: "204", errors: []int{404, 412, 422, 428}},
		"GET " + renewalPath:                         {success: "200", output: "RegistrationRenewals"},
		"GET " + fleetPath + "/{id}/registrations":   {success: "200", output: "RegistrationHistory", errors: []int{404}},
		"GET " + registrationPath + "/{id}":          {success: "200", output: "Registration", responseHeader: "ETag", errors: []int{404}},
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
		if p.In == "query" && p.Name == "status" && !p.Required && p.Example == "active" &&
			p.Schema.Default == "active" && reflect.DeepEqual(p.Schema.Enum, []string{"active", "retired", "all"}) {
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
	if hasStatus != (want.output == "Fleet") || hasOffset != (strings.HasSuffix(want.output, "History") || want.output == "MediaList") || strings.Contains(pattern, "{id}") != (op.example("path", "id") != "") ||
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
	minimum := store.Viewer
	if strings.HasPrefix(pattern, "DELETE ") || pattern == "GET "+mediaPath {
		minimum = store.Admin
	} else if want.input != "" {
		minimum = store.Member
	}
	if minimum != store.Viewer {
		statuses = append(statuses, http.StatusForbidden)
	}
	if op.Minimum != minimum {
		t.Errorf("%s minimum role is %q, want %q", pattern, op.Minimum, minimum)
	}
	if len(op.Responses) != len(statuses)+1 {
		t.Errorf("unexpected response count for %s", pattern)
	}
	for _, status := range statuses {
		ref := op.Responses[strconv.Itoa(status)].Ref
		r := doc.Components.Responses[strings.TrimPrefix(ref, "#/components/responses/")]
		media := r.Content["application/json"]
		var example errorResponse
		if !strings.HasPrefix(ref, "#/components/responses/") || !matchesSchema(r.Content, "Error") ||
			json.Unmarshal(media.Example, &example) != nil || example.Error != http.StatusText(status) || (status == 422 && example.Detail == "") ||
			(status == 401 && !r.Headers["WWW-Authenticate"].Required) {
			t.Errorf("%s has an invalid %d response", pattern, status)
		}
	}
}

func (op operation) example(in, name string) string {
	for _, p := range op.Parameters {
		if p.In == in && p.Name == name {
			value, _ := p.Example.(string)
			return value
		}
	}
	return ""
}

func matchesSchema(content map[string]mediaType, name string) bool {
	if name == "" {
		return content == nil
	}
	typ := "application/json"
	switch name {
	case "MediaUpload":
		typ = "multipart/form-data"
	case "FileContent":
		typ = "application/octet-stream"
	}
	return len(content) == 1 && content[typ].Schema.Ref == "#/components/schemas/"+name
}

// Submit the explorer's examples to the real handlers, carrying the receipt
// and profile version across requests just as an operator would.
func TestOpenAPIExamples(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(t.Context(), "INSERT INTO users(username) VALUES ('editor')"); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(t.Context(), db, "editor", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	h := New(db, slog.New(slog.DiscardHandler))
	doc := readReference(t)
	create := doc.Paths["/vehicles"]["post"]
	key := create.example("header", "Idempotency-Key")
	body := create.RequestBody.Content["application/json"].Example.String()
	receipt := request(t, h, 201, "POST", fleetPath, token, key, body)
	path := receipt.Header().Get("Location")
	profile := request(t, h, 200, "GET", path, token, "", "")
	tag := profile.Header().Get("ETag")
	edit := doc.Paths["/vehicles/{id}"]["put"].RequestBody.Content["application/json"].Example.String()
	request(t, h, 204, "PUT", path, token, tag, edit)
	request(t, h, 412, "PUT", path, token, tag, edit)
	vehicleID := strings.TrimPrefix(path, fleetPath+"/")
	if _, err := db.Exec(t.Context(), "INSERT INTO vehicles(id,display_name) VALUES ($1,'Destination')", otherID); err != nil {
		t.Fatal(err)
	}
	exampleID := doc.Paths["/vehicles/{id}"]["get"].example("path", "id")
	for _, collection := range []string{"/odometer-readings", "/fuel-fills", "/registrations"} {
		post := doc.Paths[collection]["post"]
		put := doc.Paths[collection+"/{id}"]["put"]
		input := func(op operation) string {
			return strings.ReplaceAll(op.RequestBody.Content["application/json"].Example.String(), exampleID, vehicleID)
		}
		receipt := request(t, h, 201, "POST", "/api/v1"+collection, token, post.example("header", "Idempotency-Key"), input(post))
		resource := receipt.Header().Get("Location")
		current := request(t, h, 200, "GET", resource, token, "", "")
		edit := input(put)
		patch := input(doc.Paths[collection+"/{id}"]["patch"])
		var move fuel.Reassignment
		if err := json.Unmarshal([]byte(patch), &move); err != nil || !move.VehicleID.Valid {
			t.Fatal("expected a destination in the correction example")
		}
		patch = strings.Replace(patch, move.VehicleID.String(), otherID, 1)
		if collection == "/fuel-fills" {
			var f fuel.Fill
			if err := json.Unmarshal(current.Body.Bytes(), &f); err != nil || f.OdometerReadingID == nil {
				t.Fatal("fill example did not create an observation")
			}
			sample := doc.Paths[collection+"/{id}"]["get"].Responses["200"].Content["application/json"].Example
			var example fuel.Fill
			if err := json.Unmarshal(sample, &example); err != nil || example.OdometerReadingID == nil {
				t.Fatal("expected a linked reading in the fill example")
			}
			edit = strings.ReplaceAll(edit, example.OdometerReadingID.String(), f.OdometerReadingID.String())
			if move.OdometerReadingETag == nil || !strings.HasPrefix(*move.OdometerReadingETag, `"`) || !strings.HasSuffix(*move.OdometerReadingETag, `"`) {
				t.Fatal("expected a quoted reading ETag")
			}
			reading := request(t, h, 200, "GET", readingPath+"/"+f.OdometerReadingID.String(), token, "", "")
			patch = strings.Replace(patch, strconv.Quote(*move.OdometerReadingETag), strconv.Quote(reading.Header().Get("ETag")), 1)
		}
		version := current.Header().Get("ETag")
		request(t, h, 204, "PUT", resource, token, version, edit)
		request(t, h, 412, "PUT", resource, token, version, edit)
		request(t, h, 200, "GET", path+collection, token, "", "")
		current = request(t, h, 200, "GET", resource, token, "", "")
		request(t, h, 204, "PATCH", resource, token, current.Header().Get("ETag"), patch)
	}
}

func TestMediaExamples(t *testing.T) {
	t.Parallel()
	h, _, token, _ := historyFixture(t)
	paths := readReference(t).Paths
	upload := paths["/media"]["post"]
	var fields map[string]string
	if err := json.Unmarshal(upload.RequestBody.Content["multipart/form-data"].Example, &fields); err != nil {
		t.Fatal(err)
	}
	var form []string
	for k, v := range fields {
		form = append(form, k, v)
	}
	id := sendFile(t, h, 201, token, upload.example("header", "Idempotency-Key"), form...)
	path := mediaPath + "/" + id
	read := request(t, h, 200, "GET", path, token, "", "")
	example := paths["/media/{id}"]["get"].Responses["200"].Content["application/json"].Example
	var want, got store.Original
	if json.Unmarshal(example, &want) != nil || json.Unmarshal(read.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("upload metadata or digest differs from the example")
	}
	if request(t, h, 200, "GET", path+"/content", token, "", "").Body.String() != fields["file"] {
		t.Fatal("file differs from example")
	}
	edit := paths["/media/{id}"]["put"].RequestBody.Content["application/json"].Example.String()
	request(t, h, 204, "PUT", path, token, read.Header().Get("ETag"), edit)
	fill := createdID(t, h, fillPath, token, testKey, minimalFill+"}")
	ids := strings.NewReplacer(paths["/media/{id}"]["get"].example("path", "id"), id, paths["/fuel-fills/{id}"]["get"].example("path", "id"), fill)
	attach := paths["/media-attachments"]["post"]
	body := ids.Replace(attach.RequestBody.Content["application/json"].Example.String())
	link := createdID(t, h, attachmentPath, token, attach.example("header", "Idempotency-Key"), body)
	path = attachmentPath + "/" + link
	read = request(t, h, 200, "GET", path, token, "", "")
	edit = ids.Replace(paths["/media-attachments/{id}"]["put"].RequestBody.Content["application/json"].Example.String())
	request(t, h, 204, "PUT", path, token, read.Header().Get("ETag"), edit)
	request(t, h, 200, "GET", attachmentList, token, "", "")
}
