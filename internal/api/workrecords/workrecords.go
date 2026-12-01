// Package workrecords serves work records over the API: what was done to a
// vehicle, by whom, and what it cost. One record holds one invoice, because
// the invoice is what paperwork intake reads and what a person checks a
// record against.
//
// A write states the whole record, lines included: PUT replaces it rather
// than patching it, so the change event holds two complete versions and
// lines never drift from the totals they were entered with. Deleting only
// hides a record, and an imported record stays read-only until its source
// cuts over. [store.WorkRecord] says what each field means, and
// [store.WorkRecordInput] what a write must satisfy.
package workrecords

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/store"
)

// Store is the work record storage the routes need; [store.Store] provides
// it. Its errors must follow [store.Store]'s, which
// [httpjson.Responder.Error] turns into responses.
type Store interface {
	WorkRecords(ctx context.Context, vehicleID int64) ([]store.WorkRecord, error)
	WorkRecord(ctx context.Context, id int64) (store.WorkRecord, error)
	CreateWorkRecord(ctx context.Context, actor int64, in store.WorkRecordInput) (store.WorkRecord, error)
	ReplaceWorkRecord(ctx context.Context, actor, id int64, in store.WorkRecordInput) (store.WorkRecord, error)
	DeleteWorkRecord(ctx context.Context, actor, id int64) error
}

// Routes returns the work record routes by [http.ServeMux] pattern: the
// collection at /api/v1/work-records, which ?vehicle_id=N narrows to one
// vehicle, and each record at /api/v1/work-records/{id}. They answer through
// out, and a write acts as the caller that [account.FromContext] finds in
// its request.
func Routes(s Store, out httpjson.Responder) map[string]http.HandlerFunc {
	h := handler{store: s, out: out}
	return map[string]http.HandlerFunc{
		"GET /api/v1/work-records":         h.list,
		"POST /api/v1/work-records":        h.create,
		"GET /api/v1/work-records/{id}":    h.get,
		"PUT /api/v1/work-records/{id}":    h.replace,
		"DELETE /api/v1/work-records/{id}": h.remove,
	}
}

type handler struct {
	store Store
	out   httpjson.Responder
}

// recordJSON is a work record as the routes return it. Unrecorded dates,
// numbers, and the import source are null rather than empty, so a client
// can tell "unknown" from a value.
type recordJSON struct {
	ID            int64           `json:"id"`
	VehicleID     int64           `json:"vehicle_id"`
	Status        string          `json:"status"`
	Kind          string          `json:"kind"`
	OccurredOn    *string         `json:"occurred_on"`
	Odometer      *int64          `json:"odometer"`
	Description   string          `json:"description"`
	Vendor        string          `json:"vendor"`
	InvoiceNumber string          `json:"invoice_number"`
	CostCents     *int64          `json:"cost_cents"`
	Notes         string          `json:"notes"`
	Details       json.RawMessage `json:"details"`
	Lines         []lineJSON      `json:"lines"`
	ImportSource  *string         `json:"import_source"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// lineJSON is a line as the routes return it. Quantity is a JSON number
// written from the stored decimal, so it never passes through a float.
type lineJSON struct {
	Kind        string       `json:"kind"`
	Description string       `json:"description"`
	PartNumber  string       `json:"part_number"`
	Quantity    *json.Number `json:"quantity"`
	Unit        string       `json:"unit"`
	CostCents   *int64       `json:"cost_cents"`
	Job         string       `json:"job"`
}

// recordInput is a work record as a client writes it. A missing key means
// unrecorded, or the default [store.WorkRecordInput] gives.
type recordInput struct {
	VehicleID     int64           `json:"vehicle_id"`
	Status        string          `json:"status"`
	Kind          string          `json:"kind"`
	OccurredOn    string          `json:"occurred_on"`
	Odometer      *int64          `json:"odometer"`
	Description   string          `json:"description"`
	Vendor        string          `json:"vendor"`
	InvoiceNumber string          `json:"invoice_number"`
	CostCents     *int64          `json:"cost_cents"`
	Notes         string          `json:"notes"`
	Details       json.RawMessage `json:"details"`
	Lines         []lineInput     `json:"lines"`
}

// lineInput is a line as a client writes it. Quantity stays raw so that a
// number and a string both reach the store's validation, which explains a
// bad value better than a type error would.
type lineInput struct {
	Kind        string          `json:"kind"`
	Description string          `json:"description"`
	PartNumber  string          `json:"part_number"`
	Quantity    json.RawMessage `json:"quantity"`
	Unit        string          `json:"unit"`
	CostCents   *int64          `json:"cost_cents"`
	Job         string          `json:"job"`
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	var vehicleID int64
	if text := r.URL.Query().Get("vehicle_id"); text != "" {
		id, ok := httpjson.ParseID(text)
		if !ok {
			h.out.Invalid(w, r, "vehicle_id: must be a positive integer")
			return
		}
		vehicleID = id
	}
	records, err := h.store.WorkRecords(r.Context(), vehicleID)
	if err != nil {
		h.out.Fail(w, r, err)
		return
	}
	body := struct {
		WorkRecords []recordJSON `json:"work_records"`
	}{WorkRecords: make([]recordJSON, 0, len(records))}
	for _, record := range records {
		body.WorkRecords = append(body.WorkRecords, toJSON(record))
	}
	h.out.JSON(w, r, http.StatusOK, body)
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	record, err := h.store.WorkRecord(r.Context(), id)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, toJSON(record))
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	in, ok := h.decode(w, r)
	if !ok {
		return
	}
	record, err := h.store.CreateWorkRecord(r.Context(), actor(r), in)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/work-records/"+strconv.FormatInt(record.ID, 10))
	h.out.JSON(w, r, http.StatusCreated, toJSON(record))
}

func (h handler) replace(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	in, ok := h.decode(w, r)
	if !ok {
		return
	}
	record, err := h.store.ReplaceWorkRecord(r.Context(), actor(r), id, in)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, toJSON(record))
}

func (h handler) remove(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	if err := h.store.DeleteWorkRecord(r.Context(), actor(r), id); err != nil {
		h.out.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decode reads a work record from the request body, or answers the request
// and returns false.
func (h handler) decode(w http.ResponseWriter, r *http.Request) (store.WorkRecordInput, bool) {
	var body recordInput
	if !h.out.Decode(w, r, &body) {
		return store.WorkRecordInput{}, false
	}
	in := store.WorkRecordInput{VehicleID: body.VehicleID, Status: body.Status, Kind: body.Kind,
		OccurredOn: body.OccurredOn, Odometer: body.Odometer, Description: body.Description, Vendor: body.Vendor,
		InvoiceNumber: body.InvoiceNumber, CostCents: body.CostCents, Notes: body.Notes,
		Lines: make([]store.WorkRecordLine, 0, len(body.Lines))}
	// A JSON null leaves a RawMessage holding "null" rather than empty.
	if string(body.Details) != "null" {
		in.Details = body.Details
	}
	for i, l := range body.Lines {
		quantity, ok := rawQuantity(l.Quantity)
		if !ok {
			h.out.Invalid(w, r, "lines["+strconv.Itoa(i)+"].quantity: must be a number or a string")
			return store.WorkRecordInput{}, false
		}
		in.Lines = append(in.Lines, store.WorkRecordLine{Kind: l.Kind, Description: l.Description,
			PartNumber: l.PartNumber, Quantity: quantity, Unit: l.Unit, CostCents: l.CostCents, Job: l.Job})
	}
	return in, true
}

// rawQuantity returns a quantity's text from a JSON number or string, or ""
// for null or absent. It reports false for any other JSON value.
func rawQuantity(raw json.RawMessage) (string, bool) {
	switch text := strings.TrimSpace(string(raw)); {
	case text == "" || text == "null":
		return "", true
	case text[0] == '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", false
		}
		return s, true
	case text[0] == '-' || (text[0] >= '0' && text[0] <= '9'):
		return text, true
	default:
		return "", false
	}
}

// actor is the user a request acts as. The server admits no request without
// a principal, so the zero user, which records no one, never reaches a
// write.
func actor(r *http.Request) int64 {
	p, _ := account.FromContext(r.Context())
	return p.UserID
}

func toJSON(record store.WorkRecord) recordJSON {
	out := recordJSON{ID: record.ID, VehicleID: record.VehicleID, Status: record.Status, Kind: record.Kind,
		Odometer: record.Odometer, Description: record.Description, Vendor: record.Vendor,
		InvoiceNumber: record.InvoiceNumber, CostCents: record.CostCents, Notes: record.Notes, Details: record.Details,
		Lines: make([]lineJSON, 0, len(record.Lines)), CreatedAt: record.CreatedAt.UTC(),
		UpdatedAt: record.UpdatedAt.UTC()}
	if record.OccurredOn != "" {
		out.OccurredOn = &record.OccurredOn
	}
	if record.ImportSource != "" {
		out.ImportSource = &record.ImportSource
	}
	if len(out.Details) == 0 {
		out.Details = json.RawMessage("{}")
	}
	for _, l := range record.Lines {
		line := lineJSON{Kind: l.Kind, Description: l.Description, PartNumber: l.PartNumber, Unit: l.Unit,
			CostCents: l.CostCents, Job: l.Job}
		if l.Quantity != "" {
			quantity := json.Number(l.Quantity)
			line.Quantity = &quantity
		}
		out.Lines = append(out.Lines, line)
	}
	return out
}
