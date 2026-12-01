// Package workrecords serves work records over the API: what was done to a
// vehicle, by whom, and what it cost. One record holds one invoice, because
// the invoice is what paperwork intake reads and what a person checks a
// record against.
//
// The routes speak [workrecord.WorkRecord] and [workrecord.Fields] directly:
// a request body is a record's Fields, and a response is the record as
// stored, so the workrecord package is the only definition of the wire
// format. A write states the whole record, lines included: PUT replaces it
// rather than patching it, so the change event holds two complete versions
// and lines never drift from the totals they were entered with. Deleting
// only hides a record, and an imported record stays read-only until its
// source cuts over.
package workrecords

import (
	"context"
	"net/http"
	"strconv"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/workrecord"
)

// Store is the work record storage the routes need; store.Store provides
// it. Its errors must follow store.Store's, which
// [httpjson.Responder.Error] turns into responses.
type Store interface {
	WorkRecords(ctx context.Context, vehicleID int64) ([]workrecord.WorkRecord, error)
	WorkRecord(ctx context.Context, id int64) (workrecord.WorkRecord, error)
	CreateWorkRecord(ctx context.Context, actor int64, f workrecord.Fields) (workrecord.WorkRecord, error)
	ReplaceWorkRecord(ctx context.Context, actor, id int64, f workrecord.Fields) (workrecord.WorkRecord, error)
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
	h.out.JSON(w, r, http.StatusOK, httpjson.List("work_records", records))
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
	h.out.JSON(w, r, http.StatusOK, record)
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	// Never decode into workrecord.WorkRecord: its server-owned keys, such
	// as id, would then be accepted.
	var f workrecord.Fields
	if !h.out.Decode(w, r, &f) {
		return
	}
	record, err := h.store.CreateWorkRecord(r.Context(), actor(r), f)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/work-records/"+strconv.FormatInt(record.ID, 10))
	h.out.JSON(w, r, http.StatusCreated, record)
}

func (h handler) replace(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	var f workrecord.Fields
	if !h.out.Decode(w, r, &f) {
		return
	}
	record, err := h.store.ReplaceWorkRecord(r.Context(), actor(r), id, f)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, record)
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

// actor is the user a request acts as. The server admits no request without
// a principal, so the zero user, which records no one, never reaches a
// write.
func actor(r *http.Request) int64 {
	p, _ := account.FromContext(r.Context())
	return p.UserID
}
