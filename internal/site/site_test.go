package site_test

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/site"
)

func TestNormalize(t *testing.T) {
	t.Parallel()
	logo := files.Digest(sha256.Sum256([]byte("synthetic logo")))
	for _, test := range []struct {
		name string
		f    site.Fields
		want site.Fields
	}{
		{"defaults", site.Fields{}, site.Fields{}},
		{"a name and a logo", site.Fields{SiteName: " Example Garage\t", LogoSHA256: &logo},
			site.Fields{SiteName: "Example Garage", LogoSHA256: &logo}},
		{"a blank name", site.Fields{SiteName: "  "}, site.Fields{}},
	} {
		f := test.f
		if err := f.Normalize(); err != nil || f != test.want {
			t.Errorf("Normalize() of %s = %+v, %v; want %+v", test.name, f, err, test.want)
		}
		// A second run changes nothing, so the page and the store can both
		// run it.
		if err := f.Normalize(); err != nil || f != test.want {
			t.Errorf("Normalize() of %s again = %+v, %v; want %+v", test.name, f, err, test.want)
		}
	}

	for _, test := range []struct {
		name  string
		f     site.Fields
		field string
	}{
		{"a name on two lines", site.Fields{SiteName: "Example\nGarage"}, "site_name"},
		{"a name too long", site.Fields{SiteName: strings.Repeat("x", check.MaxShortText+1)}, "site_name"},
		{"a name of invalid text", site.Fields{SiteName: "Example \xff"}, "site_name"},
		{"the zero digest", site.Fields{LogoSHA256: &files.Digest{}}, "logo_sha256"},
	} {
		var invalid *check.Error
		if err := test.f.Normalize(); !errors.As(err, &invalid) || invalid.Field != test.field {
			t.Errorf("Normalize() of %s error = %v, want a check.Error for %s", test.name, err, test.field)
		}
	}
}

func TestLogoType(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		contentType document.ContentType
		want        bool
	}{
		{document.PNG, true},
		{document.JPEG, true},
		{document.PDF, false},
		{"image/gif", false},
		{"text/plain; charset=utf-8", false},
	} {
		if got := site.LogoType(test.contentType); got != test.want {
			t.Errorf("LogoType(%q) = %v, want %v", test.contentType, got, test.want)
		}
	}
}
