// Package vehicles serves the garage's vehicles over the API. Vehicles are
// entered here, not imported, so a vehicle exists before any of its
// paperwork or fuel arrives, and everything else can point at it.
//
// A write states the whole vehicle: PUT replaces it rather than patching
// fields, so the change event holds two complete versions to compare.
// Deleting only hides a vehicle and keeps its fuel logs and work records,
// because the garage's history outlives the vehicle. A vehicle an importer
// created stays read-only until that source cuts over, so it has one writer
// at a time. [store.Vehicle] says what each field means, and
// [store.VehicleInput] what a write must satisfy.
package vehicles

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/store"
)

// Store is the vehicle storage the routes need; [store.Store] provides it.
// Its errors must follow [store.Store]'s, which [httpjson.Responder.Error]
// turns into responses.
type Store interface {
	Vehicles(ctx context.Context) ([]store.Vehicle, error)
	Vehicle(ctx context.Context, id int64) (store.Vehicle, error)
	CreateVehicle(ctx context.Context, actor int64, in store.VehicleInput) (store.Vehicle, error)
	ReplaceVehicle(ctx context.Context, actor, id int64, in store.VehicleInput) (store.Vehicle, error)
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

// vehicleJSON is a vehicle as the routes return it. Unrecorded dates,
// numbers, and the import source are null rather than empty, so a client
// can tell "unknown" from a value.
type vehicleJSON struct {
	ID               int64           `json:"id"`
	Name             string          `json:"name"`
	ModelYear        *int            `json:"model_year"`
	Make             string          `json:"make"`
	Model            string          `json:"model"`
	VIN              string          `json:"vin"`
	Plate            string          `json:"plate"`
	DistanceUnit     string          `json:"distance_unit"`
	VolumeUnit       string          `json:"volume_unit"`
	InServiceOn      *string         `json:"in_service_on"`
	AcquiredOn       *string         `json:"acquired_on"`
	AcquiredOdometer *int64          `json:"acquired_odometer"`
	RetiredOn        *string         `json:"retired_on"`
	Details          json.RawMessage `json:"details"`
	Notes            string          `json:"notes"`
	ImportSource     *string         `json:"import_source"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

// vehicleInput is a vehicle as a client writes it. A missing or null key
// means unrecorded.
type vehicleInput struct {
	Name             string          `json:"name"`
	ModelYear        *int            `json:"model_year"`
	Make             string          `json:"make"`
	Model            string          `json:"model"`
	VIN              string          `json:"vin"`
	Plate            string          `json:"plate"`
	DistanceUnit     string          `json:"distance_unit"`
	VolumeUnit       string          `json:"volume_unit"`
	InServiceOn      string          `json:"in_service_on"`
	AcquiredOn       string          `json:"acquired_on"`
	AcquiredOdometer *int64          `json:"acquired_odometer"`
	RetiredOn        string          `json:"retired_on"`
	Details          json.RawMessage `json:"details"`
	Notes            string          `json:"notes"`
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	vehicles, err := h.store.Vehicles(r.Context())
	if err != nil {
		h.out.Fail(w, r, err)
		return
	}
	body := struct {
		Vehicles []vehicleJSON `json:"vehicles"`
	}{Vehicles: make([]vehicleJSON, 0, len(vehicles))}
	for _, v := range vehicles {
		body.Vehicles = append(body.Vehicles, toJSON(v))
	}
	h.out.JSON(w, r, http.StatusOK, body)
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	vehicle, err := h.store.Vehicle(r.Context(), id)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, toJSON(vehicle))
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	in, ok := h.decode(w, r)
	if !ok {
		return
	}
	vehicle, err := h.store.CreateVehicle(r.Context(), actor(r), in)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/vehicles/"+strconv.FormatInt(vehicle.ID, 10))
	h.out.JSON(w, r, http.StatusCreated, toJSON(vehicle))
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
	vehicle, err := h.store.ReplaceVehicle(r.Context(), actor(r), id, in)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, toJSON(vehicle))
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

// decode reads a vehicle from the request body, or answers the request and
// returns false.
func (h handler) decode(w http.ResponseWriter, r *http.Request) (store.VehicleInput, bool) {
	var body vehicleInput
	if !h.out.Decode(w, r, &body) {
		return store.VehicleInput{}, false
	}
	in := store.VehicleInput{Name: body.Name, ModelYear: body.ModelYear, Make: body.Make, Model: body.Model,
		VIN: body.VIN, Plate: body.Plate, DistanceUnit: body.DistanceUnit, VolumeUnit: body.VolumeUnit,
		InServiceOn: body.InServiceOn, AcquiredOn: body.AcquiredOn, AcquiredOdometer: body.AcquiredOdometer,
		RetiredOn: body.RetiredOn, Notes: body.Notes}
	// A JSON null leaves a RawMessage holding "null" rather than empty.
	if string(body.Details) != "null" {
		in.Details = body.Details
	}
	return in, true
}

// actor is the user a request acts as. The server admits no request without
// a principal, so the zero user, which records no one, never reaches a
// write.
func actor(r *http.Request) int64 {
	p, _ := account.FromContext(r.Context())
	return p.UserID
}

func toJSON(v store.Vehicle) vehicleJSON {
	out := vehicleJSON{ID: v.ID, Name: v.Name, ModelYear: v.ModelYear, Make: v.Make, Model: v.Model, VIN: v.VIN,
		Plate: v.Plate, DistanceUnit: v.DistanceUnit, VolumeUnit: v.VolumeUnit, InServiceOn: nullable(v.InServiceOn),
		AcquiredOn: nullable(v.AcquiredOn), AcquiredOdometer: v.AcquiredOdometer, RetiredOn: nullable(v.RetiredOn),
		Details: v.Details, Notes: v.Notes, ImportSource: nullable(v.ImportSource), CreatedAt: v.CreatedAt.UTC(),
		UpdatedAt: v.UpdatedAt.UTC()}
	if len(out.Details) == 0 {
		out.Details = json.RawMessage("{}")
	}
	return out
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
