package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/workrecord"
)

// workRecordPage is the work record template's data.
type workRecordPage struct {
	frame
	Vehicle link
	Facts   []fact
	Lines   []lineRow
	// LinesTotal is the lines' costs added up, and TotalCheck compares it
	// with the record's total, since an invoice whose lines don't add up
	// was misread somewhere.
	LinesTotal, TotalCheck string
	Notes, Details         string
	Files                  []fileRow
}

type lineRow struct {
	Job, Kind, Description, PartNumber, Quantity, Cost string
}

func (a *app) workRecord(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	rec, ok := lookup(ctx, a, w, r, "work record", a.store.WorkRecord)
	if !ok {
		return
	}
	v, parent, err := a.parentVehicle(ctx, rec.VehicleID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	files, err := a.store.Attachments(ctx, attachment.OwnerWorkRecord, rec.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	page := workRecordPage{frame: a.frame(r, workRecordName(rec)), Vehicle: parent,
		Facts: facts("Date", optionalDate(rec.OccurredOn), "Odometer", distance(rec.Odometer, v),
			"Shop", rec.Vendor, "Invoice", rec.InvoiceNumber, "Total", optionalAmount(rec.CostCents),
			"Kind", string(rec.Kind), "Status", strings.ReplaceAll(string(rec.Status), "_", " "),
			"Imported from", importedFrom(rec.ImportSource)),
		Notes: strings.TrimSpace(rec.Notes), Details: indented(rec.Details), Files: fileRows(files)}
	var sum int64
	var unpriced int
	for _, line := range rec.Lines {
		row := lineRow{Job: line.Job, Kind: string(line.Kind), Description: line.Description,
			PartNumber: line.PartNumber, Cost: optionalAmount(line.CostCents)}
		if line.Quantity != nil {
			row.Quantity = strings.TrimSpace(line.Quantity.String() + " " + line.Unit)
		}
		if line.CostCents == nil {
			unpriced++
		} else {
			sum += *line.CostCents
		}
		page.Lines = append(page.Lines, row)
	}
	// An unpriced line's cost is unknown, not zero, so lines add up only
	// when every one has a cost.
	switch {
	case unpriced == 1:
		page.TotalCheck = "One line has no cost, so the lines can't be checked against the total."
	case unpriced > 1:
		page.TotalCheck = strconv.Itoa(unpriced) + " lines have no cost, so the lines can't be checked against the total."
	case len(rec.Lines) > 0:
		page.LinesTotal = amount(sum)
		page.TotalCheck = totalCheck(sum, rec.CostCents)
	}
	a.render(w, r, http.StatusOK, "workrecord", page)
}

// parentVehicle returns the vehicle a record belongs to and a link to it.
// Deleting a vehicle leaves its records, which still get their pages, so a
// deleted vehicle is a zero Vehicle, whose units are unknown, named without
// a link.
func (a *app) parentVehicle(ctx context.Context, id int64) (vehicle.Vehicle, link, error) {
	v, err := a.store.Vehicle(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return vehicle.Vehicle{}, link{Text: "a deleted vehicle"}, nil
	}
	if err != nil {
		return vehicle.Vehicle{}, link{}, err
	}
	return v, vehicleLink(v), nil
}

// totalCheck says whether lines adding up to sum match a record's total.
func totalCheck(sum int64, total *int64) string {
	switch {
	case total == nil:
		return "The record has no total to compare."
	case sum == *total:
		return "They match the total."
	}
	return "They differ from the total by " + amount(sum-*total) + "."
}

// workRecordName is a work record's title: what was done, or failing that
// its number.
func workRecordName(rec workrecord.WorkRecord) string {
	return cmpOrID(rec.Description, "Work record", rec.ID)
}

func cmpOrID(text, noun string, id int64) string {
	if text != "" {
		return text
	}
	return noun + " " + strconv.FormatInt(id, 10)
}

func vehicleLink(v vehicle.Vehicle) link {
	return link{Href: "/vehicles/" + strconv.FormatInt(v.ID, 10), Text: v.Name}
}

// registrationPage is the registration template's data.
type registrationPage struct {
	frame
	Vehicle        link
	Facts          []fact
	Notes, Details string
	Files          []fileRow
}

func (a *app) registration(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	reg, ok := lookup(ctx, a, w, r, "registration", a.store.Registration)
	if !ok {
		return
	}
	_, parent, err := a.parentVehicle(ctx, reg.VehicleID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	files, err := a.store.Attachments(ctx, attachment.OwnerRegistration, reg.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "registration", registrationPage{
		frame: a.frame(r, registrationName(reg)), Vehicle: parent,
		Facts: facts("Jurisdiction", reg.Jurisdiction, "Plate", reg.Plate, "Class", reg.Class,
			"Starts", reg.StartsOn.String(), "Expires", optionalDate(reg.ExpiresOn), "Issued", optionalDate(reg.IssuedOn),
			"Cost", optionalAmount(reg.CostCents), "Imported from", importedFrom(reg.ImportSource)),
		Notes: strings.TrimSpace(reg.Notes), Details: indented(reg.Details), Files: fileRows(files)})
}

func registrationName(reg registration.Registration) string {
	return reg.Jurisdiction + " registration, " + period(reg)
}

// attachmentPage is the attachment template's data: the file, where it is
// attached, and what each reader made of it, side by side.
type attachmentPage struct {
	frame
	Owner link
	Facts []fact
	Notes string
	// FileURL serves the file itself, which Image says to show as an image
	// rather than in a frame.
	FileURL  string
	Image    bool
	Readings []readingView
}

func (a *app) attachment(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	at, ok := lookup(ctx, a, w, r, "attachment", a.store.Attachment)
	if !ok {
		return
	}
	owner, err := a.owner(ctx, at)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	readings, err := a.store.Readings(ctx, at.FileSHA256)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	var paperless string
	if at.PaperlessID != nil {
		paperless = "document " + strconv.FormatInt(*at.PaperlessID, 10)
	}
	a.render(w, r, http.StatusOK, "attachment", attachmentPage{
		frame: a.frame(r, attachmentTitle(at)), Owner: owner,
		Facts: facts("Type", kindOf(at.ContentType), "Size", byteSize(at.ByteSize), "paperless-ngx", paperless,
			"SHA-256", at.FileSHA256.String()),
		Notes: strings.TrimSpace(at.Notes), FileURL: "/files/" + at.FileSHA256.String(),
		Image: at.ContentType != document.PDF, Readings: a.readingViews(readings)})
}

// owner links to the record an attachment belongs to, or names it without
// a link once that record is deleted.
func (a *app) owner(ctx context.Context, at attachment.Attachment) (link, error) {
	id := strconv.FormatInt(at.OwnerID, 10)
	var l link
	var err error
	switch at.OwnerType {
	case attachment.OwnerVehicle:
		var v vehicle.Vehicle
		v, err = a.store.Vehicle(ctx, at.OwnerID)
		l = vehicleLink(v)
	case attachment.OwnerWorkRecord:
		var rec workrecord.WorkRecord
		rec, err = a.store.WorkRecord(ctx, at.OwnerID)
		l = link{Href: "/work-records/" + id, Text: workRecordName(rec)}
	case attachment.OwnerRegistration:
		var reg registration.Registration
		reg, err = a.store.Registration(ctx, at.OwnerID)
		l = link{Href: "/registrations/" + id, Text: registrationName(reg)}
	default:
		return link{Text: string(at.OwnerType) + " " + id}, nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return link{Text: "a deleted " + strings.TrimSuffix(strings.ReplaceAll(string(at.OwnerType), "_", " "), "s")}, nil
	}
	return l, err
}
