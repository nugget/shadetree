package api

import (
	"reflect"
	"testing"

	"github.com/nugget/shadetree/internal/site"
)

func addSiteSchemas(t *testing.T, schemas map[string]any) {
	t.Helper()
	schemas["SiteIdentity"] = objectSchema(t, responseSchema, reflect.TypeFor[publicIdentity]())
	schemas["SiteSettings"] = objectSchema(t, responseSchema, reflect.TypeFor[site.Settings]())
	schemas["SitePatch"] = objectSchema(t, requestSchema, reflect.TypeFor[site.Settings]())
	schemas["SiteImage"] = fileSchema()
}

func describeSiteField(typ reflect.Type, name string, p map[string]any) {
	if name == "registration_warning_days" {
		p["minimum"] = 0
		p["description"] = "Calendar days before renew_by when remind_on is absent. Zero means the day itself."
		return
	}
	if typ != reflect.TypeFor[site.Settings]() && typ != reflect.TypeFor[publicIdentity]() {
		return
	}
	switch name {
	case "accent_color":
		p["pattern"] = `^#[0-9a-fA-F]{6}$`
		p["description"] = "Public sRGB accent. Reads use lowercase."
	case "url":
		p["format"] = "uri"
		p["description"] = "HTTP or HTTPS workshop website without credentials, up to 2048 bytes. Never used to identify passkeys."
	case "logo_url", "logomark_url", "favicon_url", "app_icon_url":
		p["format"] = "uri-reference"
		p["description"] = "Same-origin path for the effective PNG, including inherited artwork."
	default:
		p["minLength"] = 1
		p["maxLength"] = 256
		switch name {
		case "name":
			p["description"] = "Public workshop name used for new passkeys. Defaults to Shadetree."
		case "short_name":
			p["description"] = "Public abbreviation for compact displays. Defaults to the workshop name."
		case "time_zone":
			p["description"] = "IANA time zone for the workshop day, display and entry defaults. The workshop day defaults to UTC. Observations retain their source zones."
		case "email":
			p["format"] = "email"
		}
	}
}

func checkPublicOperation(t *testing.T, pattern string, op operation) {
	t.Helper()
	result := op.Responses["200"]
	if string(op.Security) != "[]" || op.Minimum != "" || op.Responses["401"].Ref != "" || op.Responses["403"].Ref != "" {
		t.Errorf("expected public read for %s", pattern)
	}
	output := "SiteIdentity"
	if pattern == "GET "+imagePath+"{asset}" {
		output = "SiteImage"
		if !result.Headers["ETag"].Required || op.example("path", "asset") == "" || op.Responses["404"].Ref == "" {
			t.Error("missing image contract")
		}
	}
	if !matchesSchema(result.Content, output) || op.Responses["400"].Ref == "" || op.Responses["500"].Ref == "" || op.Responses["503"].Ref == "" {
		t.Errorf("incorrect public response for %s", pattern)
	}
}
