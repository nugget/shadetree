package check_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/check"
)

// field reports the Field of err's *check.Error, or "" when err is nil, and
// fails the test when err is some other error.
func field(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	var invalid *check.Error
	if !errors.As(err, &invalid) {
		t.Fatalf("error = %v (%T), want a *check.Error", err, err)
	}
	return invalid.Field
}

func TestShortText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text, want string
		ok               bool
	}{
		{name: "trimmed", text: "  Example Coupe \t", want: "Example Coupe", ok: true},
		{name: "empty", text: "", want: "", ok: true},
		{name: "500 characters", text: strings.Repeat("é", 500), want: strings.Repeat("é", 500), ok: true},
		{name: "501 characters", text: strings.Repeat("x", 501)},
		{name: "invalid UTF-8", text: "\xff"},
		{name: "a line break", text: "a\nb"},
		{name: "a NUL", text: "a\x00b"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			text := test.text
			err := check.ShortText("vendor", &text)
			if (err == nil) != test.ok || (test.ok && text != test.want) {
				t.Fatalf("ShortText(%q) = %q, %v; want %q, ok %t", test.text, text, err, test.want, test.ok)
			}
			if !test.ok && field(t, err) != "vendor" {
				t.Fatalf("ShortText(%q) named field %q, want vendor", test.text, field(t, err))
			}
		})
	}
}

func TestNotes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text string
		ok         bool
	}{
		{name: "line breaks and tabs", text: "a\r\nb\tc", ok: true},
		{name: "20000 characters", text: strings.Repeat("x", 20000), ok: true},
		{name: "20001 characters", text: strings.Repeat("x", 20001)},
		{name: "a NUL", text: "a\x00b"},
		{name: "a bell", text: "a\ab"},
		{name: "invalid UTF-8", text: "\xff"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			err := check.Notes("notes", test.text)
			if (err == nil) != test.ok {
				t.Fatalf("Notes() error = %v, want ok %t", err, test.ok)
			}
			if !test.ok && field(t, err) != "notes" {
				t.Fatalf("Notes() named field %q, want notes", field(t, err))
			}
		})
	}
}

func TestObject(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, raw, want string
		ok              bool
	}{
		{name: "empty becomes {}", raw: "", want: "{}", ok: true},
		{name: "white space becomes {}", raw: " \n", want: "{}", ok: true},
		{name: "an object, trimmed", raw: ` {"jobs": []} `, want: `{"jobs": []}`, ok: true},
		{name: "an array", raw: `[]`},
		{name: "null becomes {}", raw: ` null `, want: "{}", ok: true},
		{name: "not JSON", raw: `{`},
		{name: "a repeated key", raw: `{"a": 1, "a": 2}`},
		{name: "a repeated key inside", raw: `{"a": {"b": 1, "b": 2}}`},
		{name: "invalid UTF-8", raw: "{\"a\": \"\xff\"}"},
		{name: "an unpaired surrogate", raw: `{"a": "\ud800"}`},
		{name: "nested to the limit", raw: nested(check.MaxDepth), want: nested(check.MaxDepth), ok: true},
		{name: "nested past the limit", raw: nested(check.MaxDepth + 1)},
		{name: "exponents at the limit", raw: `{"a": [1e30, 1E+30, 2.5e-30, 1e030]}`, want: `{"a": [1e30, 1E+30, 2.5e-30, 1e030]}`, ok: true},
		{name: "an exponent past the limit", raw: `{"a": {"b": [0, 1e31]}}`},
		{name: "a negative exponent past the limit", raw: `{"a": 1e-31}`},
		{name: "an exponent too long for an int", raw: `{"a": 1e99999999999999999999}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			raw := json.RawMessage(test.raw)
			err := check.Object("details", &raw)
			if (err == nil) != test.ok || (test.ok && string(raw) != test.want) {
				t.Fatalf("Object(%q) = %q, %v; want %q, ok %t", test.raw, raw, err, test.want, test.ok)
			}
		})
	}
}

// nested is a JSON object nested depth levels, itself the first, as in
// {"a":{"a":{}}} for 3.
func nested(depth int) string {
	return strings.Repeat(`{"a":`, depth-1) + "{}" + strings.Repeat("}", depth-1)
}

func TestOdometer(t *testing.T) {
	t.Parallel()
	for reading, ok := range map[int64]bool{0: true, 2147483647: true, -1: false, 1 << 31: false} {
		if err := check.Odometer("odometer", reading); (err == nil) != ok {
			t.Errorf("Odometer(%d) error = %v, want ok %t", reading, err, ok)
		}
	}
}

func TestErrorText(t *testing.T) {
	t.Parallel()
	if got := (&check.Error{Field: "vin", Problem: "another vehicle has it"}).Error(); got != "vin: another vehicle has it" {
		t.Errorf("Error() = %q", got)
	}
	if got := (&check.Error{Problem: "must be a date as YYYY-MM-DD"}).Error(); got != "must be a date as YYYY-MM-DD" {
		t.Errorf("Error() without a field = %q", got)
	}
}

func TestDateYear(t *testing.T) {
	t.Parallel()
	for year, ok := range map[int]bool{1900: true, 2024: true, 1899: false, 204: false} {
		err := check.DateYear("occurred_on", year)
		if (err == nil) != ok || (!ok && field(t, err) != "occurred_on") {
			t.Errorf("DateYear(%d) error = %v, want ok %t", year, err, ok)
		}
	}
}
