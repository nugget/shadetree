// Package document defines an intake document as Shadetree records it: a
// file it holds for review, where the file came from, and the rules that
// need no database. Package store saves these types, and change events
// record them as they are.
//
// A document's bytes, and its source's text for them, are files in a
// [files.Store], which a [Document] names by their digests. It holds neither
// the text nor a file name, so a change event never copies them.
package document

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/files"
)

// ContentType is a stored document's type, as [http.DetectContentType]
// names the file's first bytes. It is read from the bytes, never taken
// from a source's label, which can be wrong.
type ContentType string

// The types intake takes in.
const (
	PDF  ContentType = "application/pdf"
	JPEG ContentType = "image/jpeg"
	PNG  ContentType = "image/png"
)

// ContentTypes returns every ContentType intake takes in, in a slice the
// caller owns.
func ContentTypes() []ContentType { return []ContentType{PDF, JPEG, PNG} }

// Valid reports whether t is one of [ContentTypes].
func (t ContentType) Valid() bool { return slices.Contains(ContentTypes(), t) }

// The sizes intake takes in, in bytes, as limits for the [files.Writer]
// that stores each file.
const (
	// MaxBytes is the largest file intake takes in. It fits every original
	// in the paperless-ngx archive it was sized against, the largest of
	// which is 61,933,530 bytes.
	MaxBytes = 64 << 20
	// MaxTextBytes is the most source text kept for one file, as UTF-8. The
	// longest text in that archive is 1,262,600 bytes, for a 711-page
	// manual.
	MaxTextBytes = 16 << 20
)

// Sniff returns the type that [http.DetectContentType] finds in head, a
// file's first bytes as [files.Writer.Head] keeps them, and whether intake
// takes it. A PDF must start with %PDF-: after a newline or other bytes it
// reads as text or as binary data, and is refused.
func Sniff(head []byte) (ContentType, bool) {
	t := ContentType(http.DetectContentType(head))
	return t, t.Valid()
}

// Fields is what whoever brings a document in states about it, rather than
// what its bytes show: for now, only where it came from. Document embeds
// it, so it must never get encoding, scanning, String, or LogValue methods.
type Fields struct {
	// PaperlessID is the paperless-ngx document the file was copied from,
	// or nil for a file from anywhere else.
	PaperlessID *int64 `json:"paperless_id"`
}

// File is what Shadetree measured from a document's bytes when it stored
// them; no client states it. Document embeds it, under the same rule as
// Fields.
type File struct {
	// SHA256 is the file's digest, and so its name in the file store.
	SHA256      files.Digest `json:"file_sha256"`
	ContentType ContentType  `json:"content_type"`
	ByteSize    int64        `json:"byte_size"`
	// TextSHA256 names the source's text for the file, such as
	// paperless-ngx's OCR, as it was when the file was taken in. The text
	// is a UTF-8 file in the file store rather than a field, so lists stay
	// small and change events never copy it. It is nil when the source had
	// none.
	TextSHA256 *files.Digest `json:"text_sha256"`
}

// Document is a document as stored: what was stated about it, what was
// measured from its bytes, and what the server adds. Its JSON is what
// change events record.
type Document struct {
	ID int64 `json:"id"`
	Fields
	File
	// CreatedAt and UpdatedAt are when the document was stored and last
	// changed, in UTC.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Normalize returns a *[check.Error] when PaperlessID is set but not
// positive, since paperless-ngx numbers its documents from 1. Like every
// record's Normalize, it holds the rules that need no database; nothing in
// f has a canonical form yet, so it changes nothing.
func (f *Fields) Normalize() error {
	if f.PaperlessID != nil && *f.PaperlessID < 1 {
		return &check.Error{Field: "paperless_id", Problem: "must be positive"}
	}
	return nil
}

// Check returns a *[check.Error] for the first rule f breaks: a zero
// digest, which names no file, a type not in [ContentTypes], a size outside
// 1 to [MaxBytes], or a zero text digest. It can't see the file store, so
// committing the files that the digests name is the caller's part.
func (f File) Check() error {
	if f.SHA256.IsZero() {
		return &check.Error{Field: "file_sha256", Problem: "must not be the zero digest"}
	}
	if !f.ContentType.Valid() {
		return &check.Error{Field: "content_type", Problem: "must be one of " + list(ContentTypes())}
	}
	if f.ByteSize < 1 || f.ByteSize > MaxBytes {
		return &check.Error{Field: "byte_size", Problem: fmt.Sprintf("must be from 1 to %d", MaxBytes)}
	}
	if f.TextSHA256 != nil && f.TextSHA256.IsZero() {
		return &check.Error{Field: "text_sha256", Problem: "must not be the zero digest"}
	}
	return nil
}

// list joins types for a message, as in "application/pdf, image/jpeg".
func list(types []ContentType) string {
	text := make([]string, len(types))
	for i, t := range types {
		text[i] = string(t)
	}
	return strings.Join(text, ", ")
}
