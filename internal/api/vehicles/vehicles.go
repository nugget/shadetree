// Package vehicles serves the garage's vehicles over the API. Vehicles are
// entered here, not imported, so a vehicle exists before any of its
// paperwork or fuel arrives, and everything else can point at it.
//
// The routes speak [vehicle.Vehicle] and [vehicle.Fields] directly: a
// request body is a vehicle's Fields, and a response is the vehicle as
// stored, so the vehicle package is the only definition of the wire format.
// A write states the whole vehicle: PUT replaces it rather than patching
// fields, so the change event holds two complete versions to compare.
// Deleting only hides a vehicle and keeps its fuel logs and work records,
// because the garage's history outlives the vehicle. A vehicle an importer
// created stays read-only until that source cuts over, so it has one writer
// at a time.
package vehicles

import (
	"context"
	"net/http"
	"strconv"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/vehicle"
)

// Store is the vehicle storage the routes need; store.Store provides it.
// Its errors must follow store.Store's, which [httpjson.Responder.Error]
// turns into responses.
type Store interface {
	Vehicles(ctx context.Context) ([]vehicle.Vehicle, error)
	Vehicle(ctx context.Context, id int64) (vehicle.Vehicle, error)
	CreateVehicle(ctx context.Context, actor int64, f vehicle.Fields) (vehicle.Vehicle, error)
	ReplaceVehicle(ctx context.Context, actor, id int64, f vehicle.Fields) (vehicle.Vehicle, error)
	DeleteVehicle(ctx context.Context, actor, id int64) error
}

// Routes returns the vehicle routes by [http.ServeMux] pattern: the
// collection at /api/v1/vehicles and each vehicle at /api/v1/vehicles/{id}.
// They answer through out, and a write acts as the caller that
// [account.FromContext] finds in its request.
func Routes(s Store, out httpjson.Responder) map[string]http.HandlerFunc {
	h := handler{store: s, out: out}
	return map[string]http.HandlerFunc{
		"GET /api/v1/vehicles":         h.list,
		"POST /api/v1/vehicles":        h.create,
		"GET /api/v1/vehicles/{id}":    h.get,
		"PUT /api/v1/vehicles/{id}":    h.replace,
		"DELETE /api/v1/vehicles/{id}": h.remove,
	}
}

type handler struct {
	store Store
	out   httpjson.Responder
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	vehicles, err := h.store.Vehicles(r.Context())
	if err != nil {
		h.out.Fail(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, httpjson.List("vehicles", vehicles))
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	v, err := h.store.Vehicle(r.Context(), id)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, v)
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	// Never decode into vehicle.Vehicle: its server-owned keys, such as id,
	// would then be accepted.
	var f vehicle.Fields
	if !h.out.Decode(w, r, &f) {
		return
	}
	v, err := h.store.CreateVehicle(r.Context(), actor(r), f)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/vehicles/"+strconv.FormatInt(v.ID, 10))
	h.out.JSON(w, r, http.StatusCreated, v)
}

func (h handler) replace(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	var f vehicle.Fields
	if !h.out.Decode(w, r, &f) {
		return
	}
	v, err := h.store.ReplaceVehicle(r.Context(), actor(r), id, f)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, v)
}

func (h handler) remove(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	if err := h.store.DeleteVehicle(r.Context(), actor(r), id); err != nil {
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
