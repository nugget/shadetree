package site

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestSettings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		field string
		value Settings
		valid bool
	}{
		{"defaults", Settings{}, true},
		{"unicode", Settings{Name: new(strings.Repeat("é", 256))}, true},
		{"long", Settings{Name: new(strings.Repeat("é", 257))}, false},
		{"invalid text", Settings{Phone: new("bad\xff")}, false},
		{"whitespace", Settings{AddressLine1: new(" Street")}, false},
		{"zero", Settings{RegistrationWarningDays: new(int32(0))}, true},
		{"personal alias", Settings{TimeZone: new("localtime")}, false},
		{"named zone", Settings{TimeZone: new("Asia/Kathmandu")}, true},
		{"address only", Settings{Email: new("Example <contact@example.test>")}, false},
		{"no host", Settings{URL: new("https:///path")}, false},
		{"public website", Settings{URL: new("https://example.test:8443/garage")}, true},
		{"incomplete hex", Settings{AccentColor: new("#fff")}, false},
	} {
		t.Run(tc.field, func(t *testing.T) {
			if err := tc.value.Validate(); (err == nil) != tc.valid {
				t.Errorf("valid = %t, want %t (%v)", err == nil, tc.valid, err)
			}
		})
	}
	configured := Settings{Name: new("Example"), AccentColor: new("#ABCDEF")}
	if got := configured.Public(); got.ShortName != "Example" || got.AccentColor != "#abcdef" || *configured.AccentColor != "#ABCDEF" {
		t.Fatal("public identity must apply defaults without changing the saved fields")
	}
}

func TestArtworkBounds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		slot          Asset
		width, height int
		valid         bool
	}{
		{Logo, 2048, 10, true}, {Logo, 2049, 1, false}, {Logo, 1, 2049, false},
		{Favicon, 16, 20, false}, {Logomark, 8, 8, true}, {AppIcon, 12, 10, false}, {"unknown", 10, 10, false},
	} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, tc.width, tc.height))); err != nil {
			t.Fatal(err)
		}
		if _, err := tc.slot.Prepare(b.Bytes()); (err == nil) != tc.valid {
			t.Errorf("unexpected result for %s %dx%d: %v", tc.slot, tc.width, tc.height, err)
		}
	}
}
