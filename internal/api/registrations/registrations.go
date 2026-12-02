// Package registrations serves vehicle registrations over the API: each
// registration period, its plate, and what it cost. A vehicle's
// registrations are its history, newest period first, and the first one is
// its current registration.
//
// The routes speak [registration.Registration] and [registration.Fields]
// directly: a request body is a registration's Fields, and a response is
// the registration as stored, so the registration package is the only
// definition of the wire format. A write states the whole registration:
// PUT replaces it rather than patching it, so the change event holds two
// complete versions. Deleting only hides a registration, and an imported
// one stays read-only until its source cuts over.
package registrations

import (
	"context"
	"net/http"
	"strconv"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/registration"
)

// Store is the registration storage the routes need; store.Store provides
// it. Its errors must follow store.Store's, which
// [httpjson.Responder.Error] turns into responses.
type Store interface {
	Registrations(ctx context.Context, vehicleID int64) ([]registration.Registration, error)
	Registration(ctx context.Context, id int64) (registration.Registration, error)
	CreateRegistration(ctx context.Context, actor int64, f registration.Fields) (registration.Registration, error)
	ReplaceRegistration(ctx context.Context, actor, id int64, f registration.Fields) (registration.Registration, error)
	DeleteRegistration(ctx context.Context, actor, id int64) error
}

// Routes returns the registration routes by [http.ServeMux] pattern: the
// collection at /api/v1/registrations, which ?vehicle_id=N narrows to one
// vehicle, and each registration at /api/v1/registrations/{id}. They answer
// through out, and a write acts as the caller that [account.FromContext]
// finds in its request.
func Routes(s Store, out httpjson.Responder) map[string]http.HandlerFunc {
	h := handler{store: s, out: out}
	return map[string]http.HandlerFunc{
		"GET /api/v1/registrations":         h.list,
		"POST /api/v1/registrations":        h.create,
		"GET /api/v1/registrations/{id}":    h.get,
		"PUT /api/v1/registrations/{id}":    h.replace,
		"DELETE /api/v1/registrations/{id}": h.remove,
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
	registrations, err := h.store.Registrations(r.Context(), vehicleID)
	if err != nil {
		h.out.Fail(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, httpjson.List("registrations", registrations))
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	reg, err := h.store.Registration(r.Context(), id)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, reg)
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	// Never decode into registration.Registration: its server-owned keys,
	// such as id, would then be accepted.
	var f registration.Fields
	if !h.out.Decode(w, r, &f) {
		return
	}
	reg, err := h.store.CreateRegistration(r.Context(), actor(r), f)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/registrations/"+strconv.FormatInt(reg.ID, 10))
	h.out.JSON(w, r, http.StatusCreated, reg)
}

func (h handler) replace(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	var f registration.Fields
	if !h.out.Decode(w, r, &f) {
		return
	}
	reg, err := h.store.ReplaceRegistration(r.Context(), actor(r), id, f)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, reg)
}

func (h handler) remove(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	if err := h.store.DeleteRegistration(r.Context(), actor(r), id); err != nil {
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
