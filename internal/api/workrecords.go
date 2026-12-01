package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/store"
)

// workRecordsResponse is the body of GET /api/v1/work-records.
type workRecordsResponse struct {
	WorkRecords []workRecordJSON `json:"work_records"`
}

// workRecordJSON is a work record as the routes return it.
type workRecordJSON struct {
	ID            int64            `json:"id"`
	VehicleID     int64            `json:"vehicle_id"`
	Status        string           `json:"status"`
	Kind          string           `json:"kind"`
	OccurredOn    *string          `json:"occurred_on"`
	Odometer      *int64           `json:"odometer"`
	Description   string           `json:"description"`
	Vendor        string           `json:"vendor"`
	InvoiceNumber string           `json:"invoice_number"`
	CostCents     *int64           `json:"cost_cents"`
	Notes         string           `json:"notes"`
	Details       json.RawMessage  `json:"details"`
	Lines         []workRecordLine `json:"lines"`
	ImportSource  *string          `json:"import_source"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

// workRecordLine is a line as the routes return it.
type workRecordLine struct {
	Kind        string       `json:"kind"`
	Description string       `json:"description"`
	PartNumber  string       `json:"part_number"`
	Quantity    *json.Number `json:"quantity"`
	Unit        string       `json:"unit"`
	CostCents   *int64       `json:"cost_cents"`
	Job         string       `json:"job"`
}

// workRecordInput is the body of POST and PUT. Absent keys keep their zero
// values, which [store.WorkRecordInput] reads as unrecorded or as its
// defaults.
type workRecordInput struct {
	VehicleID     int64                 `json:"vehicle_id"`
	Status        string                `json:"status"`
	Kind          string                `json:"kind"`
	OccurredOn    *string               `json:"occurred_on"`
	Odometer      *int64                `json:"odometer"`
	Description   string                `json:"description"`
	Vendor        string                `json:"vendor"`
	InvoiceNumber string                `json:"invoice_number"`
	CostCents     *int64                `json:"cost_cents"`
	Notes         string                `json:"notes"`
	Details       json.RawMessage       `json:"details"`
	Lines         []workRecordLineInput `json:"lines"`
}

// workRecordLineInput is a line in the body of POST and PUT. Quantity is
// kept raw so that a number and a string both reach the store's validation,
// which explains a bad value better than a type error would.
type workRecordLineInput struct {
	Kind        string          `json:"kind"`
	Description string          `json:"description"`
	PartNumber  string          `json:"part_number"`
	Quantity    json.RawMessage `json:"quantity"`
	Unit        string          `json:"unit"`
	CostCents   *int64          `json:"cost_cents"`
	Job         string          `json:"job"`
}

func (h *handler) listWorkRecords(w http.ResponseWriter, r *http.Request) {
	var vehicleID int64
	if text := r.URL.Query().Get("vehicle_id"); text != "" {
		id, ok := parseID(text)
		if !ok {
			h.invalid(w, r, "vehicle_id: must be a positive integer")
			return
		}
		vehicleID = id
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	records, err := h.store.WorkRecords(ctx, vehicleID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	body := workRecordsResponse{WorkRecords: make([]workRecordJSON, 0, len(records))}
	for _, record := range records {
		body.WorkRecords = append(body.WorkRecords, toWorkRecordJSON(record))
	}
	h.writeJSON(w, r, http.StatusOK, body)
}

func (h *handler) getWorkRecord(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		h.notFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	record, err := h.store.WorkRecord(ctx, id)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, toWorkRecordJSON(record))
}

func (h *handler) createWorkRecord(w http.ResponseWriter, r *http.Request) {
	in, ok := h.decodeWorkRecord(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	record, err := h.store.CreateWorkRecord(ctx, principal(r.Context()).UserID, in)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/work-records/"+strconv.FormatInt(record.ID, 10))
	h.writeJSON(w, r, http.StatusCreated, toWorkRecordJSON(record))
}

func (h *handler) replaceWorkRecord(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		h.notFound(w, r)
		return
	}
	in, ok := h.decodeWorkRecord(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	record, err := h.store.ReplaceWorkRecord(ctx, principal(r.Context()).UserID, id, in)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, toWorkRecordJSON(record))
}

func (h *handler) deleteWorkRecord(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		h.notFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	if err := h.store.DeleteWorkRecord(ctx, principal(r.Context()).UserID, id); err != nil {
		h.writeFailure(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeFailure answers a store error: 404 for [store.ErrNotFound], 409 for
// [store.ErrReadOnly], 400 for a *[store.ValidationError], and otherwise as
// [handler.fail] does.
func (h *handler) writeFailure(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *store.ValidationError
	switch {
	case errors.Is(err, store.ErrNotFound):
		h.notFound(w, r)
	case errors.Is(err, store.ErrReadOnly):
		h.writeJSON(w, r, http.StatusConflict, errorResponse{Error: "read_only",
			Detail: "imported records change only through their importer"})
	case errors.As(err, &invalid):
		h.invalid(w, r, invalid.Error())
	default:
		h.fail(w, r, err)
	}
}

// decodeWorkRecord reads a work record from the request body. When the body
// is not one acceptable JSON object it answers the request and returns
// false.
func (h *handler) decodeWorkRecord(w http.ResponseWriter, r *http.Request) (store.WorkRecordInput, bool) {
	var body workRecordInput
	if !h.decodeJSON(w, r, &body) {
		return store.WorkRecordInput{}, false
	}
	in := store.WorkRecordInput{VehicleID: body.VehicleID, Status: body.Status, Kind: body.Kind,
		Odometer: body.Odometer, Description: body.Description, Vendor: body.Vendor, InvoiceNumber: body.InvoiceNumber,
		CostCents: body.CostCents, Notes: body.Notes, Lines: make([]store.WorkRecordLine, 0, len(body.Lines))}
	if body.OccurredOn != nil {
		in.OccurredOn = *body.OccurredOn
	}
	if string(body.Details) != "null" {
		in.Details = body.Details
	}
	for i, l := range body.Lines {
		quantity, ok := rawQuantity(l.Quantity)
		if !ok {
			h.invalid(w, r, "lines["+strconv.Itoa(i)+"].quantity: must be a number or a string")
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

// decodeJSON reads the request body, which must be application/json holding
// exactly one JSON object with no unknown keys, into dst. Otherwise it
// answers the request and returns false.
func (h *handler) decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		h.writeJSON(w, r, http.StatusUnsupportedMediaType, errorResponse{Error: "unsupported_media_type"})
		return false
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err = dec.Decode(dst)
	if err == nil {
		// Anything after the object, even another object, is refused.
		var rest json.RawMessage
		if err = dec.Decode(&rest); errors.Is(err, io.EOF) {
			return true
		}
		if err == nil {
			h.invalid(w, r, "body: must hold one JSON object")
			return false
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		h.writeJSON(w, r, http.StatusRequestEntityTooLarge, errorResponse{Error: "too_large"})
		return false
	}
	h.invalid(w, r, describeJSONError(err))
	return false
}

// describeJSONError says what is wrong with a body that did not decode,
// naming the field when it can but never repeating a value.
func describeJSONError(err error) string {
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return "body: must be a JSON object"
	case errors.As(err, &typeErr) && typeErr.Field == "":
		return "body: must be a JSON object"
	case errors.As(err, &typeErr):
		return jsonPath(typeErr.Field) + ": must be " + describeType(typeErr.Type)
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return "body: unknown field " + strings.TrimPrefix(err.Error(), "json: unknown field ")
	default:
		return "body: malformed JSON"
	}
}

// jsonPath writes a decoder's field path, such as "lines.0.kind", in the
// store's terms: "lines[0].kind".
func jsonPath(field string) string {
	var b strings.Builder
	for i, part := range strings.Split(field, ".") {
		if _, err := strconv.Atoi(part); err == nil && i > 0 {
			b.WriteString("[" + part + "]")
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(part)
	}
	return b.String()
}

// describeType names a JSON type for an error message.
func describeType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "an integer"
	case reflect.String:
		return "a string"
	case reflect.Slice, reflect.Array:
		return "an array"
	case reflect.Struct, reflect.Map:
		return "an object"
	default:
		return "another type"
	}
}

// parseID reads a record ID from a path or query: decimal digits naming a
// positive int64.
func parseID(text string) (int64, bool) {
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != text {
		return 0, false
	}
	return id, true
}

// invalid answers 400 with detail, which must not repeat the client's
// values.
func (h *handler) invalid(w http.ResponseWriter, r *http.Request, detail string) {
	h.writeJSON(w, r, http.StatusBadRequest, errorResponse{Error: "invalid_request", Detail: detail})
}

// notFound answers 404.
func (h *handler) notFound(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, r, http.StatusNotFound, errorResponse{Error: "not_found"})
}

// toWorkRecordJSON converts a stored work record for a response.
func toWorkRecordJSON(record store.WorkRecord) workRecordJSON {
	out := workRecordJSON{ID: record.ID, VehicleID: record.VehicleID, Status: record.Status, Kind: record.Kind,
		Odometer: record.Odometer, Description: record.Description, Vendor: record.Vendor,
		InvoiceNumber: record.InvoiceNumber, CostCents: record.CostCents, Notes: record.Notes, Details: record.Details,
		Lines: make([]workRecordLine, 0, len(record.Lines)), CreatedAt: record.CreatedAt.UTC(),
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
		line := workRecordLine{Kind: l.Kind, Description: l.Description, PartNumber: l.PartNumber, Unit: l.Unit,
			CostCents: l.CostCents, Job: l.Job}
		if l.Quantity != "" {
			quantity := json.Number(l.Quantity)
			line.Quantity = &quantity
		}
		out.Lines = append(out.Lines, line)
	}
	return out
}
