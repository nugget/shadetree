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
	ID         string         `json:"operationId"`
	Security   jsontext.Value `json:"security"`
	Parameters []struct {
		In       string `json:"in"`
		Name     string `json:"name"`
		Required bool   `json:"required"`
		Example  string `json:"example"`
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
			if routes[pattern] == nil || op.ID == "" || ids[op.ID] || op.Security != nil {
				t.Fatalf("unexpected route, operation ID or security override for %s", pattern)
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
	want, ok := map[string]contract{
		"GET " + fleetPath: {
			success: "200", output: "Fleet",
		},
		"POST " + fleetPath: {
			input: "NewVehicle", requestHeader: "Idempotency-Key",
			success: "201", output: "VehicleReceipt", responseHeader: "Location",
			errors: []int{403, 409, 413, 415, 422},
		},
		"GET " + fleetPath + "/{id}": {
			success: "200", output: "Vehicle", responseHeader: "ETag",
			errors: []int{403, 404},
		},
		"PUT " + fleetPath + "/{id}": {
			input: "VehicleReplacement", requestHeader: "If-Match", success: "204",
			errors: []int{403, 404, 412, 413, 415, 422, 428},
		},
	}[pattern]
	if !ok {
		t.Fatalf("add contract checks for %s", pattern)
	}
	for _, p := range op.Parameters {
		if !p.Required || p.Example == "" {
			t.Errorf("%s needs a required %s with an example", pattern, p.Name)
		}
	}
	if strings.Contains(pattern, "{id}") != (op.example("path", "id") != "") ||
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
	if len(op.Responses) != len(statuses)+1 {
		t.Errorf("unexpected response count for %s", pattern)
	}
	for _, status := range statuses {
		ref := op.Responses[strconv.Itoa(status)].Ref
		r := doc.Components.Responses[strings.TrimPrefix(ref, "#/components/responses/")]
		media := r.Content["application/json"]
		var example errorResponse
		if !strings.HasPrefix(ref, "#/components/responses/") || !matchesSchema(r.Content, "Error") ||
			json.Unmarshal(media.Example, &example) != nil || example.Error != http.StatusText(status) ||
			(status == 401 && !r.Headers["WWW-Authenticate"].Required) {
			t.Errorf("%s has an invalid %d response", pattern, status)
		}
	}
}

func (op operation) example(in, name string) string {
	for _, p := range op.Parameters {
		if p.In == in && p.Name == name {
			return p.Example
		}
	}
	return ""
}

func matchesSchema(content map[string]mediaType, name string) bool {
	if name == "" {
		return content == nil
	}
	return content["application/json"].Schema.Ref == "#/components/schemas/"+name
}

// Submit the explorer's examples to the real handlers, carrying the receipt
// and profile version across requests just as an operator would.
func TestOpenAPIExamples(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(t.Context(), "INSERT INTO users(username,is_admin) VALUES ('editor',true)"); err != nil {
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
}
