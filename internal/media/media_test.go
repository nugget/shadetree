package media

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestValidateThumbnail(t *testing.T) {
	t.Parallel()
	encodePNG := func(width, height int) []byte {
		t.Helper()
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, image.NewGray(image.Rect(0, 0, 64, 48)), nil); err != nil {
		t.Fatal(err)
	}
	square := encodePNG(1024, 1024)
	for _, tc := range []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"square PNG", square, true},
		{"rectangular JPEG", photo.Bytes(), true},
		{"missing pixels", square[:33], false},
		{"non-image", []byte("synthetic receipt"), false},
		{"too wide", encodePNG(1025, 1), false},
		{"too tall", encodePNG(1, 1025), false},
		{"too large", append(square, make([]byte, MaxThumbnailBytes)...), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateThumbnail(tc.data); (err == nil) != tc.valid {
				t.Fatalf("ValidateThumbnail() = %v, want valid %t", err, tc.valid)
			}
		})
	}
}

func decode[T any](t *testing.T, input string) T {
	t.Helper()
	var v T
	dec := json.NewDecoder(strings.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func checkJSON(t *testing.T, v any, want string) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatal("unexpected JSON representation")
	}
}

func TestUploadMetadata(t *testing.T) {
	const metadata = `{"content_type":"text/plain; charset=UTF-8","original_filename":"example.txt","source":"scanner","source_reference":"abc"}`
	u := decode[Upload](t, metadata)
	if u.Validate() == nil {
		t.Fatal("accepted metadata without the original")
	}
	u.Content = []byte("synthetic")
	if err := u.Validate(); err != nil {
		t.Fatal(err)
	}
	checkJSON(t, u, metadata)
	for _, field := range []string{"content", "byte_size", "sha256"} {
		dec := json.NewDecoder(strings.NewReader(`{"` + field + `":null}`))
		dec.DisallowUnknownFields()
		if dec.Decode(&Upload{}) == nil {
			t.Errorf("accepted %s in upload metadata", field)
		}
	}
}

func TestContentType(t *testing.T) {
	for _, tt := range []struct {
		typ   string
		valid bool
	}{
		{"application/octet-stream", true},
		{"image/heic", true},
		{"application/gpx+xml", true},
		{"", false},
		{"image", false},
		{"image/*", false},
		{"*/png", false},
		{"text/plain; charset", false},
		{"image/png\r\n", false},
	} {
		u := Upload{Content: []byte{}, Metadata: Metadata{ContentType: tt.typ}}
		if err := u.Validate(); (err == nil) != tt.valid {
			t.Errorf("type %q, valid = %t, got %v", tt.typ, tt.valid, err)
		}
	}
}

func TestInvalidAttachment(t *testing.T) {
	id := pgtype.UUID{Valid: true}
	for name, a := range map[string]Attachment{
		"journal on vehicle": {HistoryAttachment: HistoryAttachment{MediaID: id, VehicleID: &id}, WorkUpdateID: &id},
		"invalid post":       {HistoryAttachment: HistoryAttachment{MediaID: id, WorkRecordID: &id}, WorkUpdateID: &pgtype.UUID{}},
		"missing media":      {HistoryAttachment: HistoryAttachment{VehicleID: &id}},
		"missing target":     {HistoryAttachment: HistoryAttachment{MediaID: id}},
		"invalid target":     {HistoryAttachment: HistoryAttachment{MediaID: id, TireID: &pgtype.UUID{}}},
		"two targets":        {HistoryAttachment: HistoryAttachment{MediaID: id, MeasurementID: &id, MeasurementSetID: &id}},
	} {
		if a.Validate() == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
