package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/auth"
	"github.com/nugget/shadetree/internal/store"
)

func addWebSchemas(t *testing.T, schemas map[string]any) {
	t.Helper()
	for name, typ := range map[string]reflect.Type{
		"LoginInput": reflect.TypeFor[loginInput](), "EnrollmentInput": reflect.TypeFor[enrollInput](),
		"BrowserDevice": reflect.TypeFor[store.Device](), "PasskeyLabel": reflect.TypeFor[accessLabel](),
		"SessionLabel":   reflect.TypeFor[accessLabel](),
		"SessionReceipt": reflect.TypeFor[sessionReceipt](), "BrowserSession": reflect.TypeFor[store.Session](),
		"Passkey": reflect.TypeFor[store.Passkey](), "PasskeyList": reflect.TypeFor[passkeyList](), "SessionList": reflect.TypeFor[sessionList](),
	} {
		direction := responseSchema
		if strings.HasSuffix(name, "Input") || name == "BrowserDevice" || typ == reflect.TypeFor[accessLabel]() {
			direction = requestSchema
		}
		schema := objectSchema(t, direction, typ)
		properties, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatal("missing browser properties")
		}
		for _, field := range []string{"added", "expires", "last_active_at", "last_used_at"} {
			if _, ok := properties[field]; ok {
				properties[field] = map[string]string{"type": "string", "format": "date-time"}
			}
		}
		if _, ok := properties["name"]; ok {
			properties["name"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 100, "description": "Display label without control characters or surrounding whitespace."}
		}
		if name == "BrowserSession" {
			properties["passkey_id"] = map[string]string{"type": "string", "format": "uuid", "description": "Signing passkey, when present. Use the session id for sign-out."}
		}
		schemas[name] = schema
	}
	// The browser and WebAuthn library own the nested options and credential JSON.
	schemas["WebAuthnOptions"] = map[string]any{"type": "object", "required": []string{"publicKey"},
		"properties": map[string]any{"publicKey": map[string]any{"type": "object", "required": []string{"challenge"},
			"description": "Pass to PublicKeyCredential.parseCreationOptionsFromJSON or parseRequestOptionsFromJSON."}}}
}

func webProperty(typ reflect.Type) map[string]any {
	switch typ {
	case reflect.TypeFor[store.Device]():
		return map[string]any{"$ref": "#/components/schemas/BrowserDevice"}
	case reflect.TypeFor[jsontext.Value]():
		return map[string]any{"type": "object", "required": []string{"id", "rawId", "type", "response"}, "description": "PublicKeyCredential.toJSON() from the matching browser operation."}
	case reflect.TypeFor[[]store.Session]():
		return map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/BrowserSession"}}
	default:
		return map[string]any{"type": "array", "items": map[string]string{"$ref": "#/components/schemas/Passkey"}}
	}
}

func checkWebOperation(t *testing.T, pattern string, route webRoute, op operation) {
	t.Helper()
	security := []map[string][]string{{"session": {}, "sessionID": {}}}
	switch route.mode {
	case auth.Ceremony:
		security = []map[string][]string{}
		if strings.HasSuffix(pattern, "/finish") {
			security = []map[string][]string{{"challenge": {}}}
		}
	case auth.Enrollment:
		security = append(security, map[string][]string{"provision": {}})
	}
	var actual []map[string][]string
	if json.Unmarshal(op.Security, &actual) != nil || !reflect.DeepEqual(actual, security) || op.Minimum != route.minimum || !strings.HasSuffix(op.Description, roleNote(route.minimum)) {
		t.Errorf("incorrect browser access contract for %s", pattern)
	}
	var input, output string
	switch pattern {
	case "POST /api/v1/admin/users/{id}/recover":
		output = "ProvisionedLink"
		if route.minimum != store.Admin || route.mode != auth.Browser || op.example("header", "If-Match") == "" || op.example("path", "id") == "" {
			t.Error("recovery requires a verified admin session and the target account version")
		}
	case "POST /api/v1/auth/login/begin", "POST /api/v1/auth/enroll/begin":
		output = "WebAuthnOptions"
	case "POST /api/v1/auth/login/finish":
		input, output = "LoginInput", "SessionReceipt"
	case "POST /api/v1/auth/enroll/finish":
		input, output = "EnrollmentInput", "SessionReceipt"
	case "GET /api/v1/auth/session":
		output = "SessionReceipt"
	case "GET /api/v1/me/passkeys":
		output = "PasskeyList"
	case "GET /api/v1/me/sessions":
		output = "SessionList"
	case "PATCH /api/v1/me/passkeys/{id}":
		input = "PasskeyLabel"
	case "PATCH /api/v1/me/sessions/{id}":
		input = "SessionLabel"
	case "DELETE /api/v1/me/passkeys/{id}", "DELETE /api/v1/me/sessions/{id}", "DELETE /api/v1/me/sessions/others", "POST /api/v1/auth/logout":
	default:
		t.Fatalf("missing browser contract for %s", pattern)
	}
	status := "200"
	if output == "" {
		status = "204"
		if _, ok := op.Responses[status].Headers["Set-Cookie"]; ok {
			t.Errorf("unexpected cookie change for %s", pattern)
		}
	}
	if op.Responses[status].Description == "" || !matchesSchema(op.Responses[status].Content, output) || !matchesSchema(op.RequestBody.Content, input) || op.RequestBody.Required != (input != "") {
		t.Errorf("incorrect browser payload for %s", pattern)
	}
	if op.Responses["401"].Ref == "" || op.Responses["403"].Ref == "" {
		t.Errorf("missing access denial for %s", pattern)
	}
}
