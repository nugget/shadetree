package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/nugget/shadetree/internal/store"
)

// vehiclesResponse is the body of GET /api/v1/vehicles.
type vehiclesResponse struct {
	Vehicles []vehicleJSON `json:"vehicles"`
}

// vehicleJSON is a vehicle as the routes return it.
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

// vehicleInput is the body of POST and PUT. Absent and null keys keep their
// zero values, which [store.VehicleInput] reads as unrecorded.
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

func (h *handler) listVehicles(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	vehicles, err := h.store.Vehicles(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	body := vehiclesResponse{Vehicles: make([]vehicleJSON, 0, len(vehicles))}
	for _, v := range vehicles {
		body.Vehicles = append(body.Vehicles, toVehicleJSON(v))
	}
	h.writeJSON(w, r, http.StatusOK, body)
}

func (h *handler) getVehicle(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		h.notFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	vehicle, err := h.store.Vehicle(ctx, id)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, toVehicleJSON(vehicle))
}

func (h *handler) createVehicle(w http.ResponseWriter, r *http.Request) {
	in, ok := h.decodeVehicle(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	vehicle, err := h.store.CreateVehicle(ctx, principal(r.Context()).UserID, in)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/vehicles/"+strconv.FormatInt(vehicle.ID, 10))
	h.writeJSON(w, r, http.StatusCreated, toVehicleJSON(vehicle))
}

func (h *handler) replaceVehicle(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		h.notFound(w, r)
		return
	}
	in, ok := h.decodeVehicle(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	vehicle, err := h.store.ReplaceVehicle(ctx, principal(r.Context()).UserID, id, in)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, toVehicleJSON(vehicle))
}

func (h *handler) deleteVehicle(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		h.notFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()
	if err := h.store.DeleteVehicle(ctx, principal(r.Context()).UserID, id); err != nil {
		h.writeFailure(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeVehicle reads a vehicle from the request body. When the body is not
// one acceptable JSON object it answers the request and returns false.
func (h *handler) decodeVehicle(w http.ResponseWriter, r *http.Request) (store.VehicleInput, bool) {
	var body vehicleInput
	if !h.decodeJSON(w, r, &body) {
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

// toVehicleJSON converts a stored vehicle for a response.
func toVehicleJSON(v store.Vehicle) vehicleJSON {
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

// nullable returns nil for an empty string, which a response writes as null.
func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
