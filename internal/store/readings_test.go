package store_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/reading"
	"github.com/nugget/shadetree/internal/store"
)

func TestReadings(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	alice := seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	scan, photo := digestOf("synthetic scan"), digestOf("synthetic photo")
	if none, err := s.Readings(ctx, scan); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("Readings() with none = %#v, %v; want an empty slice", none, err)
	}

	// The scan's OCR, by no user, as intake would add it; then a model's
	// draft, and a better model's draft from the same prompt.
	ocr, err := s.CreateReading(ctx, 0, scan, reading.Fields{Reader: "paperless-ngx",
		Result: json.RawMessage(`{"text": "INVOICE 1001\nOil change"}`)})
	if err != nil {
		t.Fatalf("CreateReading(OCR) error = %v", err)
	}
	prompt := "Read every page. Draft the records as JSON."
	draft, err := s.CreateReading(ctx, alice, scan, reading.Fields{Reader: " example-model-1 ", Prompt: prompt,
		Result: json.RawMessage(`{"invoice_number": "1001", "cost_cents": 4999}`)})
	if err != nil {
		t.Fatalf("CreateReading(draft) error = %v", err)
	}
	better, err := s.CreateReading(ctx, alice, scan, reading.Fields{Reader: "example-model-2", Prompt: prompt,
		Result: json.RawMessage(`{"invoice_number": "1001", "cost_cents": 5099}`)})
	if err != nil {
		t.Fatalf("CreateReading(better draft) error = %v", err)
	}
	other, err := s.CreateReading(ctx, alice, photo, reading.Fields{Reader: "example-model-2",
		Result: json.RawMessage(`{"kind": "photo"}`)})
	if err != nil {
		t.Fatalf("CreateReading(photo) error = %v", err)
	}
	if draft.FileSHA256 != scan || draft.Reader != "example-model-1" || draft.Prompt != prompt ||
		draft.CreatedAt.IsZero() || !sameJSON(t, draft.Result, []byte(`{"cost_cents": 4999, "invoice_number": "1001"}`)) {
		t.Fatalf("CreateReading() = %+v", draft)
	}

	// A file's readings come oldest first, and only its own.
	for _, list := range []struct {
		file files.Digest
		want []reading.Reading
	}{
		{scan, []reading.Reading{ocr, draft, better}},
		{photo, []reading.Reading{other}},
	} {
		got, err := s.Readings(ctx, list.file)
		if err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, list.want)) {
			t.Errorf("Readings() = %+v, %v; want %+v", got, err, list.want)
		}
	}
	if got := events(t, pool, "readings", ocr.ID); len(got) != 1 || got[0].Action != "reading_created" ||
		got[0].UserID != nil || !sameSide(t, got[0].Data["after"], ocr) || got[0].Data["before"] != nil {
		t.Errorf("events of the OCR reading = %+v", got)
	}

	for _, test := range []struct {
		name  string
		file  files.Digest
		f     reading.Fields
		field string
	}{
		{"the zero digest", files.Digest{}, reading.Fields{Reader: "m", Result: json.RawMessage(`{}`)}, "file_sha256"},
		{"no reader", scan, reading.Fields{Result: json.RawMessage(`{}`)}, "reader"},
		{"no result", scan, reading.Fields{Reader: "m"}, "result"},
		{"a NUL in the result", scan, reading.Fields{Reader: "m", Result: json.RawMessage(`{"text": "a\u0000b"}`)},
			"result"},
	} {
		var invalid *check.Error
		if _, err := s.CreateReading(ctx, alice, test.file, test.f); !errors.As(err, &invalid) || invalid.Field != test.field {
			t.Errorf("CreateReading() with %s error = %v, want a check.Error for %s", test.name, err, test.field)
		}
	}
	if got, err := s.Readings(ctx, scan); err != nil || len(got) != 3 {
		t.Errorf("Readings() after refusals = %d readings, %v; want 3", len(got), err)
	}
}
