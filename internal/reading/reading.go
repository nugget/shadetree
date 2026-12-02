// Package reading defines a reading as Shadetree records it: what a reader,
// such as paperless-ngx's OCR or a vision model, made of a stored file, and
// the rules that need no database. A reading is kept so the file need not be
// read again, and so a better reader's reading of it can be compared with
// the old one before either is trusted. Package store saves these types,
// and the API sends and receives them as they are.
//
// A reading belongs to the file, by its digest, rather than to any record
// the file is attached to: it depends only on the file's bytes and on what
// read them. Readings are only added, never changed.
package reading

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/files"
)

// Fields is a reading as a client states it, and so the body of a create.
// Reading embeds it, so it must never get encoding, scanning, String, or
// LogValue methods: they would be promoted.
type Fields struct {
	// Reader names what produced the reading, such as "paperless-ngx" for
	// its OCR or a model's name, and is required. It is short text.
	Reader string `json:"reader"`
	// Prompt is the instructions the reader was given, at most as long as
	// notes may be, or empty for a reader that takes none, such as OCR.
	Prompt string `json:"prompt"`
	// Result is the reading, a JSON object: {"text": "…"} for a file's
	// text, or a model's draft of the records a scan holds.
	Result json.RawMessage `json:"result"`
}

// Reading is a reading as stored: its Fields, the file it reads, and what
// the server adds. Its JSON is what the API answers with and what change
// events record.
type Reading struct {
	ID int64 `json:"id"`
	// FileSHA256 names the stored file that was read.
	FileSHA256 files.Digest `json:"file_sha256"`
	Fields
	// CreatedAt is when the reading was stored, in UTC.
	CreatedAt time.Time `json:"created_at"`
}

// Normalize trims f's reader and checks every rule that needs no database,
// returning the first problem as a *[check.Error]. Whether the file is
// stored is for whoever holds the file store to check.
func (f *Fields) Normalize() error {
	if err := check.ShortText("reader", &f.Reader); err != nil {
		return err
	}
	if f.Reader == "" {
		return &check.Error{Field: "reader", Problem: "is required"}
	}
	if err := check.Notes("prompt", f.Prompt); err != nil {
		return err
	}
	// check.Object reads a missing object as {}, which suits details but
	// would store a reading of nothing.
	if trimmed := bytes.TrimSpace(f.Result); len(trimmed) == 0 || string(trimmed) == "null" {
		return &check.Error{Field: "result", Problem: "is required"}
	}
	return check.Object("result", &f.Result)
}
