package api

import (
	"reflect"
	"testing"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/store"
)

func addAccountSchemas(t *testing.T, schemas map[string]any) {
	t.Helper()
	schemas["Account"] = objectSchema(t, responseSchema, reflect.TypeFor[accountResponse]())
	schemas["Preferences"] = objectSchema(t, responseSchema, reflect.TypeFor[account.Preferences]())
	schemas["PreferencePatch"] = objectSchema(t, requestSchema, reflect.TypeFor[account.Patch]())
}

func describeAccountField(name string, prop map[string]any, direction schemaDirection) {
	switch name {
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
