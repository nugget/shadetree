package document_test

import (
	"crypto/sha256"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

func ptr[T any](v T) *T { return &v }

// pdf is a synthetic PDF.
const pdf = "%PDF-1.4\n%synthetic\n%%EOF\n"

func TestSniff(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, head string
		want       document.ContentType
		ok         bool
	}{
		{name: "PDF", head: pdf, want: document.PDF, ok: true},
		{name: "PNG", head: "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR", want: document.PNG, ok: true},
		{name: "JPEG", head: "\xff\xd8\xff\xe0\x00\x10JFIF\x00", want: document.JPEG, ok: true},
		{name: "GIF", head: "GIF89a\x01\x00\x01\x00", want: "image/gif"},
		{name: "HEIC", head: "\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic", want: "application/octet-stream"},
		{name: "text", head: "INVOICE 1001\n", want: "text/plain; charset=utf-8"},
		{name: "empty", head: "", want: "text/plain; charset=utf-8"},
		{name: "a PDF after a newline", head: "\n" + pdf, want: "text/plain; charset=utf-8"},
		{name: "a PDF after binary bytes", head: "\x00\x01" + pdf, want: "application/octet-stream"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := document.Sniff([]byte(tt.head))
			if got != tt.want || ok != tt.ok {
				t.Fatalf("Sniff(%q) = %q, %t; want %q, %t", tt.head, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestContentTypes(t *testing.T) {
	t.Parallel()
	for _, ct := range document.ContentTypes() {
		if !ct.Valid() {
			t.Errorf("%q is listed but not Valid", ct)
		}
	}
	for _, ct := range []document.ContentType{"", "image/gif", "APPLICATION/PDF", "text/plain; charset=utf-8"} {
		if ct.Valid() {
			t.Errorf("%q is Valid, want it refused", ct)
		}
	}
	// The list is the caller's to change.
	document.ContentTypes()[0] = "image/gif"
	if !document.PDF.Valid() || document.ContentType("image/gif").Valid() {
		t.Error("changing a returned list changed the types")
	}
}

// TestLimits checks that each cap still holds the largest file of its kind
// in the archive it was sized against, as its doc comment promises.
func TestLimits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		limit, largest int64
	}{
		{name: "MaxBytes", limit: document.MaxBytes, largest: 61_933_530},
		{name: "MaxTextBytes", limit: document.MaxTextBytes, largest: 1_262_600},
	}
	for _, tt := range tests {
		if tt.limit < tt.largest {
			t.Errorf("%s = %d, below the largest known file of %d bytes", tt.name, tt.limit, tt.largest)
		}
	}
}

func TestFieldsNormalize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		id   *int64
		ok   bool
	}{
		{name: "from anywhere else", ok: true},
		{name: "from paperless-ngx", id: ptr(int64(5)), ok: true},
		{name: "zero", id: ptr(int64(0))},
		{name: "negative", id: ptr(int64(-1))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := document.Fields{PaperlessID: tt.id}
			err := f.Normalize()
			var invalid *check.Error
			switch {
			case tt.ok:
				if err != nil {
					t.Fatalf("Normalize() error = %v, want none", err)
				}
			case !errors.As(err, &invalid) || invalid.Field != "paperless_id":
				t.Fatalf("Normalize() error = %v, want a check.Error for paperless_id", err)
			case strings.Contains(invalid.Problem, strconv.FormatInt(*tt.id, 10)):
				t.Fatalf("check.Error %q repeats the value", invalid.Error())
			}
		})
	}
}

func TestFileCheck(t *testing.T) {
	t.Parallel()
	text := files.Digest(sha256.Sum256([]byte("INVOICE 1001\n")))
	valid := document.File{SHA256: files.Digest(sha256.Sum256([]byte(pdf))), ContentType: document.PDF,
		ByteSize: int64(len(pdf))}
	tests := []struct {
		name  string
		edit  func(*document.File)
		field string // empty when the file is valid
	}{
		{name: "a PDF without text", edit: func(*document.File) {}},
		{name: "a PDF with text", edit: func(f *document.File) { f.TextSHA256 = &text }},
		{name: "a JPEG", edit: func(f *document.File) { f.ContentType = document.JPEG }},
		{name: "a PNG", edit: func(f *document.File) { f.ContentType = document.PNG }},
		{name: "the largest file", edit: func(f *document.File) { f.ByteSize = document.MaxBytes }},
		{name: "a zero digest", edit: func(f *document.File) { f.SHA256 = files.Digest{} }, field: "file_sha256"},
		{name: "no type", edit: func(f *document.File) { f.ContentType = "" }, field: "content_type"},
		{name: "an unknown type", edit: func(f *document.File) { f.ContentType = "image/x-sentinel" }, field: "content_type"},
		{name: "an empty file", edit: func(f *document.File) { f.ByteSize = 0 }, field: "byte_size"},
		{name: "a negative size", edit: func(f *document.File) { f.ByteSize = -1 }, field: "byte_size"},
		{name: "a byte too large", edit: func(f *document.File) { f.ByteSize = document.MaxBytes + 1 }, field: "byte_size"},
		{name: "a zero text digest", edit: func(f *document.File) { f.TextSHA256 = &files.Digest{} }, field: "text_sha256"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := valid
			tt.edit(&f)
			err := f.Check()
			var invalid *check.Error
			switch {
			case tt.field == "" && err != nil:
				t.Fatalf("Check() error = %v, want none", err)
			case tt.field != "" && (!errors.As(err, &invalid) || invalid.Field != tt.field):
				t.Fatalf("Check() error = %v, want a check.Error for %s", err, tt.field)
			case tt.field != "" && strings.Contains(invalid.Error(), "sentinel"):
				t.Fatalf("check.Error %q repeats the value", invalid.Error())
			}
		})
	}
}
