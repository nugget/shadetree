package api

import (
	"reflect"
	"testing"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/store"
)

func addAccountSchemas(t *testing.T, schemas map[string]any) {
	t.Helper()
	schemas["ProfilePicture"] = fileSchema()
	schemas["Account"] = objectSchema(t, responseSchema, reflect.TypeFor[accountResponse]())
	schemas["Preferences"] = objectSchema(t, responseSchema, reflect.TypeFor[account.Preferences]())
	schemas["PreferencePatch"] = objectSchema(t, requestSchema, reflect.TypeFor[account.Patch]())
	schemas["UserProfile"] = objectSchema(t, requestSchema, reflect.TypeFor[account.Profile]())
	schemas["User"] = objectSchema(t, responseSchema, reflect.TypeFor[account.User]())
	schemas["UserList"] = objectSchema(t, responseSchema, reflect.TypeFor[userList]())
	schemas["PendingLink"] = objectSchema(t, responseSchema, reflect.TypeFor[account.PendingLink]())
	schemas["ProvisionedLink"] = objectSchema(t, responseSchema, reflect.TypeFor[store.ProvisionedLink]())
}

// Revalidate an existing picture or fetch the empty slot's first version.
func pictureResponses(t *testing.T, pattern string, op operation) int {
	t.Helper()
	if pattern != "GET "+picturePath {
		return 0
	}
	if op.Responses["304"].Description == "" || op.Responses["304"].Content != nil {
		t.Errorf("missing revalidation response for %s", pattern)
	}
	empty := op.Responses["204"]
	if !empty.Headers["ETag"].Required || empty.Content != nil {
		t.Error("missing empty picture ETag")
	}
	return 2
}

func describeUserField(typ reflect.Type, name string, prop map[string]any) {
	switch typ {
	case reflect.TypeFor[account.Preferences](), reflect.TypeFor[account.Patch]():
		switch name {
		case "distance_unit":
			prop["description"] = "Suggested unit for new entries when the vehicle has no configured odometer unit. Omitted when unset."
		case "date_format":
			prop["enum"] = []any{"iso", "mdy", "dmy", "dmy_dot", "mdy_text", "dmy_text"}
			prop["description"] = "Date display. Use iso for 2026-03-14, mdy for 03/14/2026, dmy for 14/03/2026 or dmy_dot for 14.03.2026. " +
				"Use mdy_text for Mar 14, 2026 or dmy_text for 14 Mar 2026 with month names in the device language. Unset follows the device."
		case "time_format":
			prop["enum"] = []any{"12h", "24h"}
			prop["description"] = "Clock display. Use 12h for 2:05 PM or 24h for 14:05 (hours 00–23). Unset follows the device. The time zone stays the same."
		}
	case reflect.TypeFor[account.Profile](), reflect.TypeFor[account.User]():
		switch name {
		case "username":
			prop["description"] = "Unique login name. No leading dash, control characters or surrounding whitespace."
			if typ == reflect.TypeFor[account.Profile]() {
				prop["minLength"] = 1
				prop["maxLength"] = 256
			}
		case "display_name":
			delete(prop, "minLength")
			if typ == reflect.TypeFor[account.Profile]() {
				prop["maxLength"] = 256
			}
			prop["description"] = "Name on work records. Omit or send an empty string to use the username. No control characters or surrounding whitespace."
		case "disabled":
			prop["description"] = "Time access ended. Absent for enabled accounts."
		case "has_passkey":
			prop["description"] = "At least one registered passkey remains, even if access is disabled."
		}
	case reflect.TypeFor[account.PendingLink](), reflect.TypeFor[store.ProvisionedLink]():
		switch name {
		case "expires":
			prop["description"] = "The link stops working at this instant."
		case "issued_by":
			prop["description"] = "Issuing administrator. Absent for CLI links."
		case "url":
			prop["format"] = "uri"
			prop["description"] = "Secret enrollment URL. Share privately. Never log or store it."
		}
	}
}

func describeAccountField(name string, prop map[string]any, direction schemaDirection) {
	switch name {
	case "picture_url":
		prop["format"] = "uri-reference"
		prop["description"] = "Same-origin path to an enabled user's profile PNG. Requires authentication. Omitted when unavailable."
	case "role":
		prop["enum"] = []any{store.Viewer, store.Member, store.Admin}
	case "appearance":
		prop["enum"] = []any{"system", "light", "dark"}
		prop["description"] = "In system mode, follow this device’s appearance setting."
	case "vehicle_sort":
		prop["enum"] = []any{"alphabetical", "recent", "custom"}
		prop["description"] = "Track recent selections on this device."
	case "vehicle_order":
		prop["description"] = "Complete custom sequence of unique nonzero UUIDs, including hidden vehicles."
	default:
		return
	}
	// A missing PATCH key keeps the saved choice. Only GET promises defaults.
	if direction == responseSchema {
		defaults := account.Patch{}.Effective()
		switch name {
		case "appearance":
			prop["default"] = defaults.Appearance
		case "vehicle_sort":
			prop["default"] = defaults.VehicleSort
		case "vehicle_order":
			prop["default"] = defaults.VehicleOrder
		}
	}
}
