package api

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

// Preserve hand-written examples, parameters and prose when refreshing
// the access information shown in the interactive reference.
type documentedOperation struct {
	ID          string                    `json:"operationId"`
	Tags        []string                  `json:"tags"`
	Summary     string                    `json:"summary"`
	Description string                    `json:"description"`
	Minimum     store.Role                `json:"x-shadetree-minimum-role,omitzero"`
	Other       jsontext.Value            `json:",embed"`
	Parameters  jsontext.Value            `json:"parameters,omitzero"`
	RequestBody jsontext.Value            `json:"requestBody,omitzero"`
	Responses   map[string]jsontext.Value `json:"responses"`
	Security    jsontext.Value            `json:"security,omitzero"`
}

// Keep the hand-written path order in the explorer. Rewrite only operation
// objects, leaving nested schemas and example objects alone.
func describeRoles(t *testing.T, raw jsontext.Value) jsontext.Value {
	t.Helper()
	var out bytes.Buffer
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	enc := jsontext.NewEncoder(&out)
	routes := (server{}).archiveRoutes()
	web := (server{}).webRoutes()
	public := (server{}).publicRoutes()
	for {
		tok, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := enc.WriteToken(tok); err != nil {
			t.Fatal(err)
		}
		if dec.StackDepth() != 3 || tok.Kind() != '"' || dec.PeekKind() != '{' {
			continue
		}
		ptr := dec.StackPointer()
		if ptr.Parent().Parent() != "/paths" {
			continue
		}
		pattern := strings.ToUpper(ptr.LastToken()) + " /api/v1" + ptr.Parent().LastToken()
		if public[pattern] != nil {
			// Public reads have no role note or authentication errors.
			delete(public, pattern)
			continue
		}
		role := routes[pattern].minimum
		route, browser := web[pattern]
		if browser {
			role = route.minimum
			delete(web, pattern)
		} else if !role.Allows(store.Guest) {
			t.Fatalf("missing operation or role for %s", pattern)
		}
		var op documentedOperation
		if err := json.UnmarshalDecode(dec, &op); err != nil {
			t.Fatal(err)
		}
		if op.Responses == nil {
			t.Fatalf("missing responses for %s", pattern)
		}
		op.setRole(role)
		if !browser {
			// Account-only operations inherit the document's security requirements.
			op.Security = nil
			if role == store.Guest {
				op.Security = jsontext.Value(`[{"bearer":[]},{"session":[],"sessionID":[]},{}]`)
			}
		}
		if err := json.MarshalEncode(enc, op, json.Deterministic(true)); err != nil {
			t.Fatal(err)
		}
		delete(routes, pattern)
	}
	for pattern := range public {
		t.Fatalf("missing public operation for %s", pattern)
	}
	for pattern := range web {
		t.Fatalf("missing browser operation for %s", pattern)
	}
	for pattern := range routes {
		t.Fatalf("missing OpenAPI operation for %s", pattern)
	}
	return out.Bytes()
}

func roleNote(role store.Role) string {
	if role == store.Guest {
		return "\n\nAnyone who can connect to this Shadetree server can read this resource when guest access is enabled. Otherwise, sign in or use a bearer token."
	}
	if role == "" {
		return ""
	}
	return "\n\nMinimum role is **" + string(role) + "**."
}

func (op *documentedOperation) setRole(role store.Role) {
	op.Description = strings.TrimSuffix(op.Description, roleNote(op.Minimum)) + roleNote(role)
	op.Minimum = role
	op.Responses["403"] = jsontext.Value(`{"$ref":"#/components/responses/Forbidden"}`)
}

// Check the permission policy independently of the route declarations.
func expectedMinimum(pattern, input string) store.Role {
	switch {
	case pattern == "PATCH "+preferencesPath, pattern == "PUT "+picturePath, pattern == "DELETE "+picturePath:
		return store.Viewer
	case strings.HasPrefix(pattern, "DELETE "), strings.HasPrefix(pattern, "GET /api/v1/admin/"), strings.Contains(pattern, " "+usersPath),
		pattern == "GET "+mediaPath, pattern == "PATCH "+settingsPath, pattern == "PUT "+imagePath+"{asset}":
		return store.Admin
	case input != "", pattern == "GET /api/v1/about":
		return store.Member
	case strings.HasPrefix(pattern, "GET /api/v1/me/"), pattern == "GET /api/v1/me", pattern == "GET "+settingsPath, strings.HasPrefix(pattern, "GET /api/v1/users/"):
		return store.Viewer
	default:
		return store.Guest
	}
}
