package reading_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/reading"
)

func TestNormalize(t *testing.T) {
	t.Parallel()
	f := reading.Fields{Reader: "  example-model  ", Prompt: "Read every page.\n\tThen draft the records.",
		Result: json.RawMessage(` {"kind": "repair_order"} `)}
	if err := f.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if f.Reader != "example-model" || string(f.Result) != `{"kind": "repair_order"}` {
		t.Fatalf("Normalize() = %+v, want the reader and result trimmed", f)
	}
	ocr := reading.Fields{Reader: "paperless-ngx", Result: json.RawMessage(`{"text": "INVOICE 1001"}`)}
	if err := ocr.Normalize(); err != nil {
		t.Errorf("Normalize() of a reading without a prompt error = %v", err)
	}

	for _, test := range []struct {
		name  string
		f     reading.Fields
		field string
	}{
		{"no reader", reading.Fields{Result: json.RawMessage(`{}`)}, "reader"},
		{"a blank reader", reading.Fields{Reader: " ", Result: json.RawMessage(`{}`)}, "reader"},
		{"a long reader", reading.Fields{Reader: strings.Repeat("x", check.MaxShortText+1), Result: json.RawMessage(`{}`)},
			"reader"},
		{"a long prompt", reading.Fields{Reader: "m", Prompt: strings.Repeat("x", check.MaxNotes+1),
			Result: json.RawMessage(`{}`)}, "prompt"},
		{"no result", reading.Fields{Reader: "m"}, "result"},
		{"a null result", reading.Fields{Reader: "m", Result: json.RawMessage(" null ")}, "result"},
		{"text that isn't in an object", reading.Fields{Reader: "m", Result: json.RawMessage(`"INVOICE 1001"`)},
			"result"},
		{"a result nested too deep", reading.Fields{Reader: "m",
			Result: json.RawMessage(strings.Repeat(`{"a":`, check.MaxDepth+1) + "1" + strings.Repeat("}", check.MaxDepth+1))},
			"result"},
	} {
		var invalid *check.Error
		if err := test.f.Normalize(); !errors.As(err, &invalid) || invalid.Field != test.field {
			t.Errorf("Normalize() with %s error = %v, want a check.Error for %s", test.name, err, test.field)
		}
	}
}
