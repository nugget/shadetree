// Package registration defines a vehicle registration as Shadetree records
// it: one registration period, from the day it starts to the day it
// expires, with its plate, class, and cost, and the rules that need no
// database. Renewing adds a registration, so a vehicle's registrations are
// its history, and the one whose period starts last is current, even before
// that day: a renewal paid ahead means none is due. Package store saves
// these types, and the API sends and receives them as they are, so the
// struct tags below are both the wire format and the change history's.
package registration

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
)

// Fields is a registration as a person records it, and so the body of a
// create or a replace. A nil pointer is unrecorded, and so is an empty
// string. Registration embeds it, so it must never get encoding, scanning,
// String, or LogValue methods: they would be promoted.
type Fields struct {
	// VehicleID names a vehicle that has not been deleted.
	VehicleID int64 `json:"vehicle_id"`
	// Jurisdiction is where the vehicle is registered, and is required: an
	// ISO 3166-2 code such as US-TX, or an ISO 3166-1 alpha-2 code such as
	// DE where registration is national. It is stored upper-cased.
	Jurisdiction string `json:"jurisdiction"`
	// Plate is the plate this registration was issued for, upper-cased as
	// a vehicle's is, while the vehicle's own Plate is the one on it now.
	// Class is the kind of registration, such as "passenger" or "antique".
	// Both are short text.
	Plate string `json:"plate"`
	Class string `json:"class"`
	// StartsOn is the first day of the period, and is required. IssuedOn is
	// when it was issued or paid, which for a renewal paid ahead comes
	// before StartsOn, or nil when nothing records the day.
	StartsOn civil.Date  `json:"starts_on"`
	IssuedOn *civil.Date `json:"issued_on"`
	// ExpiresOn is the last day of the period, no earlier than StartsOn.
	// The jurisdiction sets it, so a renewal is due by it rather than by a
	// schedule. Nil means the registration does not lapse, as for a vehicle
	// filed as kept off the road.
	ExpiresOn *civil.Date `json:"expires_on"`
	// CostCents is the fees and taxes paid for the period.
	CostCents *int64 `json:"cost_cents"`
	// Details is a JSON object for what a jurisdiction adds, such as a
	// sticker number, while its shape settles. A stored registration always
	// has one, {} when there is nothing in it.
	Details json.RawMessage `json:"details"`
	Notes   string          `json:"notes"`
}

// Registration is a registration as stored: its Fields and what the server
// adds. Its JSON is what the API answers with and what change events
// record.
type Registration struct {
	ID int64 `json:"id"`
	Fields
	// ImportSource names the importer and source row of an imported
	// registration, which only that importer may change. It is nil for one
	// entered in Shadetree.
	ImportSource *string `json:"import_source"`
	// CreatedAt and UpdatedAt are when the registration was stored and last
	// changed, in UTC.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Normalize puts f in the form a registration is stored in, with its text
// trimmed, its jurisdiction and plate upper-cased, and missing details as
// {}, and checks every rule that needs no database. It returns the first
// problem as a *[check.Error]. Whether the vehicle exists is the store's to
// check.
func (f *Fields) Normalize() error {
	if f.VehicleID <= 0 {
		return &check.Error{Field: "vehicle_id", Problem: "is required"}
	}
	f.Jurisdiction = strings.ToUpper(strings.TrimSpace(f.Jurisdiction))
	if !validJurisdiction(f.Jurisdiction) {
		return &check.Error{Field: "jurisdiction",
			Problem: "must be an ISO 3166-2 code such as US-TX, or an ISO 3166-1 alpha-2 code such as DE"}
	}
	for _, text := range []struct {
		field string
		value *string
	}{{"plate", &f.Plate}, {"class", &f.Class}} {
		if err := check.ShortText(text.field, text.value); err != nil {
			return err
		}
	}
	f.Plate = strings.ToUpper(f.Plate)
	if f.StartsOn.IsZero() {
		return &check.Error{Field: "starts_on", Problem: "is required"}
	}
	for _, date := range []struct {
		field string
		value *civil.Date
	}{{"starts_on", &f.StartsOn}, {"issued_on", f.IssuedOn}, {"expires_on", f.ExpiresOn}} {
		if err := civil.Check(date.field, date.value); err != nil {
			return err
		}
	}
	if f.ExpiresOn != nil && f.ExpiresOn.Before(f.StartsOn) {
		return &check.Error{Field: "expires_on", Problem: "must not be before starts_on"}
	}
	if f.CostCents != nil && *f.CostCents < 0 {
		return &check.Error{Field: "cost_cents", Problem: "must not be negative"}
	}
	if err := check.Notes("notes", f.Notes); err != nil {
		return err
	}
	return check.Object("details", &f.Details)
}

// validJurisdiction reports whether code, already upper-cased, is two
// letters, optionally followed by a hyphen and one to three letters or
// digits, the forms of ISO 3166-1 alpha-2 and ISO 3166-2 codes. It checks
// the form alone, so a code that ISO never assigned passes.
func validJurisdiction(code string) bool {
	country, subdivision, hasSubdivision := strings.Cut(code, "-")
	if len(country) != 2 || !onlyIn(country, false) {
		return false
	}
	return !hasSubdivision || (len(subdivision) >= 1 && len(subdivision) <= 3 && onlyIn(subdivision, true))
}

// onlyIn reports whether text holds only the letters A to Z, and the digits
// 0 to 9 when digits is set.
func onlyIn(text string, digits bool) bool {
	for i := range len(text) {
		c := text[i]
		if (c < 'A' || c > 'Z') && (!digits || c < '0' || c > '9') {
			return false
		}
	}
	return true
}
