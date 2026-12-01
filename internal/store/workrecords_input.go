package store

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nugget/shadetree/internal/decimal"
)

// WorkRecordInput is a work record as a client writes it. The zero value of
// a field means unrecorded, except as noted.
type WorkRecordInput struct {
	// VehicleID must name a vehicle that has not been deleted.
	VehicleID int64
	// Status defaults to "done" and Kind to "service" when empty.
	Status string
	Kind   string
	// OccurredOn is YYYY-MM-DD with a year from 1900 on, and is required
	// when Status is "done".
	OccurredOn string
	// Odometer, when not nil, is from 0 to 2147483647.
	Odometer *int64
	// Description, Vendor, InvoiceNumber, and each line's text fields are
	// trimmed of surrounding white space and hold at most 500 characters
	// with no control characters. Notes hold at most 20000 characters and
	// may contain line breaks and tabs.
	Description   string
	Vendor        string
	InvoiceNumber string
	// CostCents, when not nil, must not be negative.
	CostCents *int64
	Notes     string
	// Details must be a JSON object, or empty for {}, that PostgreSQL can
	// store as jsonb: its text holds no NUL characters (\u0000), unpaired
	// surrogates, or invalid UTF-8, and its numbers are within the range of
	// PostgreSQL's numeric type.
	Details json.RawMessage
	// Lines holds at most 1000 lines. A line's Kind defaults to "part".
	Lines []WorkRecordLine
}

// normalize applies in's defaults, trims its text, and checks every rule in
// [WorkRecordInput]'s documentation except that its vehicle exists. It
// returns the first problem as a *ValidationError.
func (in *WorkRecordInput) normalize() error {
	if in.VehicleID <= 0 {
		return &ValidationError{Field: "vehicle_id", Problem: "is required"}
	}
	in.Status = cmp.Or(in.Status, "done")
	if !slices.Contains(workStatuses, in.Status) {
		return &ValidationError{Field: "status", Problem: "must be one of " + strings.Join(workStatuses, ", ")}
	}
	in.Kind = cmp.Or(in.Kind, "service")
	if !slices.Contains(workKinds, in.Kind) {
		return &ValidationError{Field: "kind", Problem: "must be one of " + strings.Join(workKinds, ", ")}
	}
	if err := checkDate("occurred_on", in.OccurredOn); err != nil {
		return err
	}
	if in.OccurredOn == "" && in.Status == "done" {
		return &ValidationError{Field: "occurred_on", Problem: "is required when status is done"}
	}
	if in.Odometer != nil && (*in.Odometer < 0 || *in.Odometer > math.MaxInt32) {
		return &ValidationError{Field: "odometer", Problem: fmt.Sprintf("must be from 0 to %d", math.MaxInt32)}
	}
	if in.CostCents != nil && *in.CostCents < 0 {
		return &ValidationError{Field: "cost_cents", Problem: "must not be negative"}
	}
	for _, f := range []struct {
		name string
		text *string
	}{{"description", &in.Description}, {"vendor", &in.Vendor}, {"invoice_number", &in.InvoiceNumber}} {
		if err := checkShortText(f.name, f.text); err != nil {
			return err
		}
	}
	if err := checkNotes(in.Notes); err != nil {
		return err
	}
	if err := normalizeDetails(&in.Details); err != nil {
		return err
	}
	if len(in.Lines) > maxLines {
		return &ValidationError{Field: "lines", Problem: fmt.Sprintf("must hold at most %d lines", maxLines)}
	}
	// The lines are normalized in a copy, so the caller's slice is left as
	// it was.
	in.Lines = append([]WorkRecordLine{}, in.Lines...)
	for i := range in.Lines {
		if err := in.Lines[i].normalize(fmt.Sprintf("lines[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

// normalize applies a line's defaults, trims its text, and checks it; field
// prefixes the names in its errors.
func (l *WorkRecordLine) normalize(field string) error {
	l.Kind = cmp.Or(l.Kind, "part")
	if !slices.Contains(lineKinds, l.Kind) {
		return &ValidationError{Field: field + ".kind", Problem: "must be one of " + strings.Join(lineKinds, ", ")}
	}
	for _, f := range []struct {
		name string
		text *string
	}{{"description", &l.Description}, {"part_number", &l.PartNumber}, {"unit", &l.Unit}, {"job", &l.Job}} {
		if err := checkShortText(field+"."+f.name, f.text); err != nil {
			return err
		}
	}
	if l.Quantity == "" {
		return nil
	}
	_, fraction, _ := strings.Cut(l.Quantity, ".")
	scaled, err := decimal.ParseScaled(l.Quantity, quantityScale)
	if err != nil || len(fraction) > quantityScale || scaled > maxQuantity {
		return &ValidationError{Field: field + ".quantity",
			Problem: "must be a non-negative decimal below 10000000 with at most 3 places"}
	}
	l.Quantity = formatQuantity(scaled)
	return nil
}
