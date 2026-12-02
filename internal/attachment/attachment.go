// Package attachment defines an attachment as Shadetree records it: a stored
// file, such as a scanned invoice or a photo, put on the record it belongs
// to, and the rules that need no database. Package store saves these types,
// and the API sends and receives them as they are, so the struct tags below
// are both the wire format and the change history's.
//
// The file lives in a [files.Store] under its digest, and an attachment
// names it by that digest. So one file can be attached to several records,
// as a scan that holds two invoices is attached to both work records, and
// attaching a file again stores nothing new.
package attachment

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

// OwnerType names the kind of record an attachment belongs to by the table
// that holds it, as change events name it.
type OwnerType string

// The kinds of record that take attachments.
const (
	OwnerVehicle      OwnerType = "vehicles"
	OwnerWorkRecord   OwnerType = "work_records"
	OwnerRegistration OwnerType = "registrations"
)

// OwnerTypes returns every OwnerType, in a slice the caller owns.
func OwnerTypes() []OwnerType { return []OwnerType{OwnerVehicle, OwnerWorkRecord, OwnerRegistration} }

// Valid reports whether t is one of [OwnerTypes].
func (t OwnerType) Valid() bool { return slices.Contains(OwnerTypes(), t) }

// Check returns a *[check.Error] naming owner_type unless t is one of
// [OwnerTypes], for any input that names an owner, such as a query that
// lists one record's attachments.
func (t OwnerType) Check() error {
	if t.Valid() {
		return nil
	}
	return &check.Error{Field: "owner_type", Problem: "must be one of " + list(OwnerTypes())}
}

// MaxBytes is the largest file that can be attached. It is the largest that
// intake takes in, which fits every document in the paperless-ngx archive
// it was sized against.
const MaxBytes = document.MaxBytes

// Fields is an attachment as a person records it, and so the body of a
// create or a replace. Attachment embeds it, so it must never get encoding,
// scanning, String, or LogValue methods: they would be promoted.
type Fields struct {
	// OwnerType and OwnerID name the record the file belongs to, which must
	// exist and not have been deleted.
	OwnerType OwnerType `json:"owner_type"`
	OwnerID   int64     `json:"owner_id"`
	// FileSHA256 names a file already in the file store, such as one that
	// an upload stored.
	FileSHA256 files.Digest `json:"file_sha256"`
	// Title is short text, such as "Repair order 1234".
	Title string `json:"title"`
	Notes string `json:"notes"`
	// PaperlessID is the paperless-ngx document the file was copied from,
	// or nil.
	PaperlessID *int64 `json:"paperless_id"`
}

// File is what Shadetree measured from a stored file's bytes; no client
// states it. Attachment embeds it, under the same rule as Fields.
type File struct {
	// ContentType is the file's type as [document.Sniff] reads its first
	// bytes, never as a client labels it.
	ContentType document.ContentType `json:"content_type"`
	ByteSize    int64                `json:"byte_size"`
}

// Attachment is an attachment as stored: its Fields, what was measured from
// the file they name, and what the server adds. Its JSON is what the API
// answers with and what change events record.
type Attachment struct {
	ID int64 `json:"id"`
	Fields
	File
	// CreatedAt and UpdatedAt are when the attachment was made and last
	// changed, in UTC.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Upload is a file as storing it answers: the digest that an attachment's
// Fields names it by, and what was measured from its bytes.
type Upload struct {
	FileSHA256 files.Digest `json:"file_sha256"`
	File
}

// Normalize trims f's text and checks every rule that needs no database,
// returning the first problem as a *[check.Error]. Running it again changes
// nothing. Whether the owner exists is the store's to check, and whether
// the file does is for whoever holds the file store.
func (f *Fields) Normalize() error {
	if err := f.OwnerType.Check(); err != nil {
		return err
	}
	if f.OwnerID <= 0 {
		return &check.Error{Field: "owner_id", Problem: "is required"}
	}
	if f.FileSHA256.IsZero() {
		return &check.Error{Field: "file_sha256", Problem: "is required"}
	}
	if err := check.ShortText("title", &f.Title); err != nil {
		return err
	}
	if err := check.Notes("notes", f.Notes); err != nil {
		return err
	}
	if f.PaperlessID != nil && *f.PaperlessID < 1 {
		return &check.Error{Field: "paperless_id", Problem: "must be positive"}
	}
	return nil
}

// Check returns a *[check.Error] when f could not have been measured from
// a file that can be attached: one whose type is not in
// [document.ContentTypes], or whose size is outside 1 to [MaxBytes].
func (f File) Check() error {
	if !f.ContentType.Valid() {
		return &check.Error{Field: "content_type", Problem: "must be one of " + list(document.ContentTypes())}
	}
	if f.ByteSize < 1 || f.ByteSize > MaxBytes {
		return &check.Error{Field: "byte_size", Problem: fmt.Sprintf("must be from 1 to %d", MaxBytes)}
	}
	return nil
}

// list joins enumeration values for a message, as in "vehicles,
// work_records".
func list[T ~string](values []T) string {
	text := make([]string, len(values))
	for i, v := range values {
		text[i] = string(v)
	}
	return strings.Join(text, ", ")
}
