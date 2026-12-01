// Package workrecord defines a work record as Shadetree records it: what was
// done to a vehicle, by whom, and what it cost, as one invoice or one visit.
// It holds what a person writes, what the server adds when it stores that,
// and the rules that need no database. It is the single definition of a
// work record: package store saves and reads these types, and the API sends
// and receives them as they are, so the struct tags below are both the wire
// format and the change history's.
package workrecord

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
)

// Status says whether work is still to come. Only done records count toward
// maintenance schedules, so a planned oil change doesn't reset one.
type Status string

// The statuses.
const (
	StatusPlanned    Status = "planned"
	StatusInProgress Status = "in_progress"
	StatusDone       Status = "done"
)

// Statuses returns every Status, in a slice the caller owns.
func Statuses() []Status { return []Status{StatusPlanned, StatusInProgress, StatusDone} }

// Valid reports whether s is one of [Statuses].
func (s Status) Valid() bool { return slices.Contains(Statuses(), s) }

// Kind says what sort of work a record is. A baseline is work known only
// secondhand, such as a previous owner's receipts.
type Kind string

// The kinds.
const (
	KindService    Kind = "service"
	KindRepair     Kind = "repair"
	KindUpgrade    Kind = "upgrade"
	KindInspection Kind = "inspection"
	KindExpense    Kind = "expense"
	KindBaseline   Kind = "baseline"
)

// Kinds returns every Kind, in a slice the caller owns.
func Kinds() []Kind {
	return []Kind{KindService, KindRepair, KindUpgrade, KindInspection, KindExpense, KindBaseline}
}

// Valid reports whether k is one of [Kinds].
func (k Kind) Valid() bool { return slices.Contains(Kinds(), k) }

// LineKind says what a line charged for. Tax and discount lines let a record
// hold an invoice exactly as printed.
type LineKind string

// The line kinds.
const (
	LinePart     LineKind = "part"
	LineLabor    LineKind = "labor"
	LineFee      LineKind = "fee"
	LineTax      LineKind = "tax"
	LineDiscount LineKind = "discount"
	LineOther    LineKind = "other"
)

// LineKinds returns every LineKind, in a slice the caller owns.
func LineKinds() []LineKind {
	return []LineKind{LinePart, LineLabor, LineFee, LineTax, LineDiscount, LineOther}
}

// Valid reports whether k is one of [LineKinds].
func (k LineKind) Valid() bool { return slices.Contains(LineKinds(), k) }

// MaxLines is the most lines a record may hold, far beyond any real invoice.
const MaxLines = 1000

// Line is one thing a record used or charged, in the order the invoice
// lists it.
type Line struct {
	// Kind defaults to part.
	Kind LineKind `json:"kind"`
	// Description, PartNumber, Unit, and Job are short text. Job is the
	// shop's label for the job the line belongs to, such as "B" on a repair
	// order that letters its jobs.
	Description string    `json:"description"`
	PartNumber  string    `json:"part_number"`
	Quantity    *Quantity `json:"quantity"`
	Unit        string    `json:"unit"`
	// CostCents is negative for a discount or a credit.
	CostCents *int64 `json:"cost_cents"`
	Job       string `json:"job"`
}

// Fields is a work record as a person records it, and so the body of a
// create or a replace. A nil pointer is unrecorded, and so is an empty
// string. Fields must never get encoding, scanning, String, or LogValue
// methods: WorkRecord embeds it, so such a method would be promoted and
// replace WorkRecord's own.
type Fields struct {
	// VehicleID names a vehicle that has not been deleted.
	VehicleID int64 `json:"vehicle_id"`
	// Status defaults to done and Kind to service.
	Status Status `json:"status"`
	Kind   Kind   `json:"kind"`
	// OccurredOn is the day the work was done, required once it is done.
	OccurredOn *civil.Date `json:"occurred_on"`
	Odometer   *int64      `json:"odometer"`
	// Description, Vendor, and InvoiceNumber are short text. InvoiceNumber
	// is the shop's invoice or repair order number, which finds a second
	// scan of the same invoice.
	Description   string `json:"description"`
	Vendor        string `json:"vendor"`
	InvoiceNumber string `json:"invoice_number"`
	// CostCents is the total paid, tax included. The lines are detail and
	// need not add up to it.
	CostCents *int64 `json:"cost_cents"`
	Notes     string `json:"notes"`
	// Details is a JSON object for what else the paperwork says while its
	// shape settles, such as the shop's jobs with their own totals. A stored
	// record always has one, {} when there is nothing in it.
	Details json.RawMessage `json:"details"`
	Lines   []Line          `json:"lines"`
}

// WorkRecord is a work record as stored: its Fields and what the server
// adds. Its JSON is what the API answers with and what change events
// record. A stored record's Lines is never nil.
type WorkRecord struct {
	ID int64 `json:"id"`
	Fields
	// ImportSource names the importer and source row of an imported record,
	// which only that importer may change. It is nil for a record entered in
	// Shadetree.
	ImportSource *string `json:"import_source"`
	// CreatedAt and UpdatedAt are when the record was stored and last
	// changed, in UTC.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Normalize puts f in the form a work record is stored in, with its
// defaults applied, its text trimmed, and missing details as {}, and checks
// every rule that needs no database. It changes a copy of the lines, never
// the caller's. It returns the first problem as a *[check.Error]; a line's
// problems are named as in lines[2].kind. Whether the vehicle exists is the
// store's to check.
func (f *Fields) Normalize() error {
	if f.VehicleID <= 0 {
		return &check.Error{Field: "vehicle_id", Problem: "is required"}
	}
	f.Status = cmp.Or(f.Status, StatusDone)
	if !f.Status.Valid() {
		return &check.Error{Field: "status", Problem: "must be one of " + list(Statuses())}
	}
	f.Kind = cmp.Or(f.Kind, KindService)
	if !f.Kind.Valid() {
		return &check.Error{Field: "kind", Problem: "must be one of " + list(Kinds())}
	}
	if err := civil.Check("occurred_on", f.OccurredOn); err != nil {
		return err
	}
	if f.OccurredOn == nil && f.Status == StatusDone {
		return &check.Error{Field: "occurred_on", Problem: "is required when status is done"}
	}
	if f.Odometer != nil {
		if err := check.Odometer("odometer", *f.Odometer); err != nil {
			return err
		}
	}
	if f.CostCents != nil && *f.CostCents < 0 {
		return &check.Error{Field: "cost_cents", Problem: "must not be negative"}
	}
	for _, text := range []struct {
		field string
		value *string
	}{{"description", &f.Description}, {"vendor", &f.Vendor}, {"invoice_number", &f.InvoiceNumber}} {
		if err := check.ShortText(text.field, text.value); err != nil {
			return err
		}
	}
	if err := check.Notes("notes", f.Notes); err != nil {
		return err
	}
	if err := check.Object("details", &f.Details); err != nil {
		return err
	}
	if len(f.Lines) > MaxLines {
		return &check.Error{Field: "lines", Problem: fmt.Sprintf("must hold at most %d lines", MaxLines)}
	}
	f.Lines = slices.Clone(f.Lines)
	for i := range f.Lines {
		if err := f.Lines[i].normalize(fmt.Sprintf("lines[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

// normalize applies a line's defaults, trims its text, and checks it; field
// prefixes the names in its errors.
func (l *Line) normalize(field string) error {
	l.Kind = cmp.Or(l.Kind, LinePart)
	if !l.Kind.Valid() {
		return &check.Error{Field: field + ".kind", Problem: "must be one of " + list(LineKinds())}
	}
	for _, text := range []struct {
		name  string
		value *string
	}{{"description", &l.Description}, {"part_number", &l.PartNumber}, {"unit", &l.Unit}, {"job", &l.Job}} {
		if err := check.ShortText(field+"."+text.name, text.value); err != nil {
			return err
		}
	}
	if l.Quantity != nil && (*l.Quantity < 0 || *l.Quantity > MaxQuantity) {
		return &check.Error{Field: field + ".quantity", Problem: "must be from 0 to " + MaxQuantity.String()}
	}
	return nil
}

// list joins enumeration values for a message, as in "planned, done".
func list[T ~string](values []T) string {
	text := make([]string, len(values))
	for i, v := range values {
		text[i] = string(v)
	}
	return strings.Join(text, ", ")
}
