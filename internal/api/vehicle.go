package api

import (
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

type vehicleReceipt struct {
	ID pgtype.UUID `json:"id"`
}

func (s server) createVehicle(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	keys := r.Header.Values("Idempotency-Key")
	var key pgtype.UUID
	if len(keys) != 1 || !parseID(keys[0], &key) || key.Bytes == [16]byte{} {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	v, ok := s.readProfile(w, r)
	if !ok {
		return
	}
	id, err := store.CreateVehicle(r.Context(), s.db, actor.ID, key, v)
	if err != nil {
		s.vehicleError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/vehicles/"+id.String())
	s.write(r.Context(), w, http.StatusCreated, vehicleReceipt{id})
}

func (s server) vehicleProfile(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	if !parseID(r.PathValue("id"), &id) || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.URL.RawQuery != "" {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	v, version, err := store.VehicleProfile(r.Context(), s.db, id)
	if err != nil {
		s.vehicleError(w, r, err)
		return
	}
	w.Header().Set("ETag", `"`+version+`"`)
	s.write(r.Context(), w, http.StatusOK, v)
}

func (s server) replaceVehicle(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	var id pgtype.UUID
	if !parseID(r.PathValue("id"), &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	tags := r.Header.Values("If-Match")
	if len(tags) == 0 {
		s.fail(r.Context(), w, http.StatusPreconditionRequired)
		return
	}
	// Require one strong tag from the profile read. A wildcard would
	// allow an editor to overwrite a different version.
	if len(tags) != 1 || len(tags[0]) < 3 || tags[0][0] != '"' || tags[0][len(tags[0])-1] != '"' {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	v, ok := s.readProfile(w, r)
	if !ok {
		return
	}
	version := tags[0][1 : len(tags[0])-1]
	if err := store.ReplaceVehicle(r.Context(), s.db, actor.ID, id, version, v); err != nil {
		s.vehicleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pgtype accepts undashed IDs and skips over separator bytes. Keep a single
// UUID spelling on the wire, allowing either case for hexadecimal digits.
func parseID(value string, id *pgtype.UUID) bool {
	return id.Scan(value) == nil && id.Valid && strings.EqualFold(id.String(), value)
}

func decodeID(data []byte, id *pgtype.UUID) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil || !parseID(value, id) {
		return errors.New("invalid UUID")
	}
	return nil
}

func (s server) readProfile(w http.ResponseWriter, r *http.Request) (vehicle.Vehicle, bool) {
	var v vehicle.Vehicle
	if r.URL.RawQuery != "" {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return v, false
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Encoding") != "" {
		s.fail(r.Context(), w, http.StatusUnsupportedMediaType)
		return v, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		s.fail(r.Context(), w, http.StatusRequestEntityTooLarge)
		return v, false
	}
	if err != nil || json.Unmarshal(body, &v, json.RejectUnknownMembers(true), json.WithUnmarshalers(json.UnmarshalFunc(decodeID))) != nil {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return v, false
	}
	return v, true
}

func (s server) vehicleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, database.ErrKeyConflict):
		s.fail(r.Context(), w, http.StatusConflict)
	case errors.Is(err, store.ErrStaleProfile):
		s.fail(r.Context(), w, http.StatusPreconditionFailed)
	case errors.Is(err, store.ErrVehicleNotFound):
		s.fail(r.Context(), w, http.StatusNotFound)
	case errors.Is(err, store.ErrInvalidVehicle):
		s.fail(r.Context(), w, http.StatusUnprocessableEntity)
	default:
		s.databaseError(r.Context(), w, err)
	}
}
