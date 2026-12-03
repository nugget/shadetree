package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/reading"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/workrecord"
)

// fact is one labeled value on a record's page.
type fact struct{ Label, Value string }

// facts pairs each label with the value after it, leaving out the pairs
// whose value is empty, so a page lists only what the record holds.
func facts(pairs ...string) []fact {
	var list []fact
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			list = append(list, fact{Label: pairs[i], Value: pairs[i+1]})
		}
	}
	return list
}

// link is another page a page points to. A link without an Href, such as
// to a record that was deleted, shows as text.
type link struct{ Href, Text string }

// fileRow is one attachment in a record's list of paperwork.
type fileRow struct {
	ID          int64
	Title, Kind string
	Size        string
}

func fileRows(list []attachment.Attachment) []fileRow {
	rows := make([]fileRow, 0, len(list))
	for _, at := range list {
		rows = append(rows, fileRow{ID: at.ID, Title: attachmentTitle(at), Kind: kindOf(at.ContentType),
			Size: byteSize(at.ByteSize)})
	}
	return rows
}

func attachmentTitle(at attachment.Attachment) string {
	return cmpOrID(at.Title, "Attachment", at.ID)
}

// kindOf names a stored file's type the way a person would.
func kindOf(t document.ContentType) string {
	switch t {
	case document.PDF:
		return "PDF"
	case document.JPEG:
		return "JPEG"
	case document.PNG:
		return "PNG"
	}
	return string(t)
}

// byteSize shows a size in bytes in decimal units, as file browsers do.
func byteSize(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.0f KB", float64(n)/1e3)
	}
	return strconv.FormatInt(n, 10) + " bytes"
}

// amount shows cents that may be negative, such as a discount line's.
func amount(cents int64) string {
	if cents < 0 {
		return "-" + money(-cents)
	}
	return money(cents)
}

func optionalAmount(cents *int64) string {
	if cents == nil {
		return ""
	}
	return amount(*cents)
}

func optionalDate(d *civil.Date) string {
	if d == nil {
		return ""
	}
	return d.String()
}

// indented shows a JSON object with two-space indents, or "" for an empty
// one, so a page leaves out details that hold nothing.
func indented(raw json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil || buf.String() == "{}" {
		return strings.TrimSpace(string(raw))
	}
	return buf.String()
}

// distance shows an odometer reading with its vehicle's unit, or without
// one when the vehicle, having been deleted, is a zero Vehicle.
func distance(reading *int64, v vehicle.Vehicle) string {
	if reading == nil {
		return ""
	}
	text := groupDigits(strconv.FormatInt(*reading, 10))
	if v.DistanceUnit == "" {
		return text
	}
	return text + " " + unitsOf(v).Distance
}

// importedFrom names an importer from a record's import_source, as the
// fuel log does, or "" for a record entered in Shadetree.
func importedFrom(source *string) string {
	switch {
	case source == nil:
		return ""
	case strings.HasPrefix(*source, "lubelogger:"):
		return "LubeLogger"
	case strings.HasPrefix(*source, "roadtrip:"):
		return "Road Trip"
	}
	return "an importer"
}

// workRecordRow is one work record in a vehicle's list.
type workRecordRow struct {
	ID                                        int64
	Date, Odometer, Description, Vendor, Cost string
	Invoice                                   string
	Flags                                     []string
	Files                                     int
}

// registrationRow is one registration in a vehicle's list.
type registrationRow struct {
	ID                                int64
	Period, Jurisdiction, Plate, Cost string
	Files                             int
}

// period shows a registration's dates, from its start to its last day.
func period(r registration.Registration) string {
	if r.ExpiresOn == nil {
		return r.StartsOn.String() + " onward"
	}
	return r.StartsOn.String() + " to " + r.ExpiresOn.String()
}

// recordSections fills in a vehicle page's records and paperwork. Every
// attachment is read once and counted by owner, rather than once a record.
func (a *app) recordSections(ctx context.Context, page *vehiclePage, v vehicle.Vehicle) error {
	records, err := a.store.WorkRecords(ctx, v.ID)
	if err != nil {
		return err
	}
	registrations, err := a.store.Registrations(ctx, v.ID)
	if err != nil {
		return err
	}
	all, err := a.store.Attachments(ctx, "", 0)
	if err != nil {
		return err
	}
	type owner struct {
		kind attachment.OwnerType
		id   int64
	}
	counts := map[owner]int{}
	var own []attachment.Attachment
	for _, at := range all {
		counts[owner{at.OwnerType, at.OwnerID}]++
		if at.OwnerType == attachment.OwnerVehicle && at.OwnerID == v.ID {
			own = append(own, at)
		}
	}
	for _, r := range records {
		row := workRecordRow{ID: r.ID, Odometer: distance(r.Odometer, v), Description: r.Description,
			Vendor: r.Vendor, Invoice: r.InvoiceNumber, Cost: optionalAmount(r.CostCents),
			Files: counts[owner{attachment.OwnerWorkRecord, r.ID}]}
		row.Date = optionalDate(r.OccurredOn)
		if r.Status != workrecord.StatusDone {
			row.Flags = append(row.Flags, strings.ReplaceAll(string(r.Status), "_", " "))
		}
		if r.Kind != workrecord.KindService {
			row.Flags = append(row.Flags, string(r.Kind))
		}
		page.WorkRecords = append(page.WorkRecords, row)
	}
	for _, r := range registrations {
		page.Registrations = append(page.Registrations, registrationRow{ID: r.ID, Period: period(r),
			Jurisdiction: r.Jurisdiction, Plate: r.Plate, Cost: optionalAmount(r.CostCents),
			Files: counts[owner{attachment.OwnerRegistration, r.ID}]})
	}
	page.Files = fileRows(own)
	page.Facts = vehicleFacts(v)
	page.Details, page.Notes = indented(v.Details), strings.TrimSpace(v.Notes)
	return nil
}

func vehicleFacts(v vehicle.Vehicle) []fact {
	acquired := optionalDate(v.AcquiredOn)
	if odometer := distance(v.AcquiredOdometer, v); odometer != "" {
		acquired = strings.TrimSpace(acquired + " at " + odometer)
	}
	return facts("VIN", v.VIN, "Plate", v.Plate, "In service", optionalDate(v.InServiceOn), "Acquired", acquired,
		"Retired", optionalDate(v.RetiredOn))
}

// pathID reads the {id} in r's path, accepting only a positive integer in
// canonical decimal form, so "+7" and "007" are not also record 7 and each
// record has exactly one URL.
func pathID(r *http.Request) (int64, bool) {
	text := r.PathValue("id")
	id, err := strconv.ParseInt(text, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == text
}

// lookup runs find with ctx for the record r's path names, answering a 404
// page for a missing record or a malformed ID and a 500 for anything else;
// ok reports whether find succeeded. what names the record in the 404.
func lookup[T any](ctx context.Context, a *app, w http.ResponseWriter, r *http.Request, what string,
	find func(ctx context.Context, id int64) (T, error)) (T, bool) {
	var zero T
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r, what)
		return zero, false
	}
	value, err := find(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		a.notFound(w, r, what)
		return zero, false
	case err != nil:
		a.serverError(w, r, err)
		return zero, false
	}
	return value, true
}

// readingView is one reading of a file, ready to show.
type readingView struct {
	Reader, Date, Prompt string
	// Text is an OCR reading's text, or any other result as indented JSON.
	Text string
	OCR  bool
}

func (a *app) readingViews(list []reading.Reading) []readingView {
	views := make([]readingView, 0, len(list))
	for _, rd := range list {
		view := readingView{Reader: rd.Reader, Date: a.date(rd.CreatedAt), Prompt: strings.TrimSpace(rd.Prompt)}
		var ocr map[string]json.RawMessage
		var text string
		if json.Unmarshal(rd.Result, &ocr) == nil && len(ocr) == 1 && json.Unmarshal(ocr["text"], &text) == nil {
			view.Text, view.OCR = text, true
		} else {
			view.Text = indented(rd.Result)
		}
		views = append(views, view)
	}
	return views
}
