package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/validation"
)

type recordReceipt struct {
	ID pgtype.UUID `json:"id"`
}

type creator[T any] func(context.Context, *pgxpool.Pool, pgtype.UUID, pgtype.UUID, T) (pgtype.UUID, error)

func createRecord[T any](s server, create creator[T]) archiveHandler {
	return func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		key, ok := s.requestKey(w, r)
		var v T
		if !ok || !s.readJSON(w, r, &v) {
			return
		}
		saveRecord(s, w, r, actor, key, v, create)
	}
}

func (s server) requestKey(w http.ResponseWriter, r *http.Request) (pgtype.UUID, bool) {
	keys := r.Header.Values("Idempotency-Key")
	var key pgtype.UUID
	if len(keys) != 1 || !parseID(keys[0], &key) || key.Bytes == [16]byte{} {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return pgtype.UUID{}, false
	}
	return key, true
}

func saveRecord[T any](s server, w http.ResponseWriter, r *http.Request, actor store.Actor, key pgtype.UUID, v T, create creator[T]) {
	id, err := create(r.Context(), s.db, actor.ID, key, v)
	if err != nil {
		s.recordError(w, r, "create", err)
		return
	}
	w.Header().Set("Location", r.URL.Path+"/"+id.String())
	s.write(r.Context(), w, http.StatusCreated, recordReceipt{id})
}

func readID(r *http.Request, id *pgtype.UUID) bool {
	return parseID(r.PathValue("id"), id) && r.ContentLength == 0 && len(r.TransferEncoding) == 0 && r.URL.RawQuery == ""
}

func readRecord[T any](s server, read func(context.Context, *pgxpool.Pool, pgtype.UUID) (T, string, error)) archiveHandler {
	return func(w http.ResponseWriter, r *http.Request, _ store.Actor) {
		var id pgtype.UUID
		if !readID(r, &id) {
			s.fail(r.Context(), w, http.StatusBadRequest)
			return
		}
		v, version, err := read(r.Context(), s.db, id)
		if err != nil {
			s.recordError(w, r, "read", err)
			return
		}
		w.Header().Set("ETag", `"`+version+`"`)
		s.write(r.Context(), w, http.StatusOK, v)
	}
}

func editRecord[T any](s server, edit func(context.Context, *pgxpool.Pool, pgtype.UUID, pgtype.UUID, string, T) error) archiveHandler {
	return func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		var id pgtype.UUID
		if !parseID(r.PathValue("id"), &id) {
			s.fail(r.Context(), w, http.StatusBadRequest)
			return
		}
		version, ok := s.matchVersion(w, r)
		if !ok {
			return
		}
		var v T
		if !s.readJSON(w, r, &v) {
			return
		}
		if err := edit(r.Context(), s.db, actor.ID, id, version, v); err != nil {
			s.recordError(w, r, "edit", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// A wildcard or a list of alternatives would let an editor change a version
// other than the one they inspected. Require one strong tag on all changes.
func (s server) matchVersion(w http.ResponseWriter, r *http.Request) (string, bool) {
	return s.matchHeader(w, r, "If-Match")
}

func (s server) matchHeader(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	tags := r.Header.Values(name)
	if len(tags) == 0 {
		s.fail(r.Context(), w, http.StatusPreconditionRequired)
		return "", false
	}
	if len(tags) != 1 || len(tags[0]) < 3 || tags[0][0] != '"' || tags[0][len(tags[0])-1] != '"' || strings.Count(tags[0], `"`) != 2 {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return "", false
	}
	return tags[0][1 : len(tags[0])-1], true
}

// Require both signals so a dropped header or an older server that rejects
// query parameters cannot silently turn a paired withdrawal into a single one.
func (s server) withdrawFill(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	const header = "If-Match-Odometer"
	var id pgtype.UUID
	paired := r.URL.RawQuery == "withdraw_odometer=true"
	if !parseID(r.PathValue("id"), &id) || r.ContentLength != 0 || len(r.TransferEncoding) != 0 ||
		!paired && (r.URL.RawQuery != "" || len(r.Header.Values(header)) != 0) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	version, ok := s.matchVersion(w, r)
	if !ok {
		return
	}
	var meter string
	if paired {
		meter, ok = s.matchHeader(w, r, header)
		if !ok {
			return
		}
	}
	retained, err := store.WithdrawFill(r.Context(), s.db, actor.ID, id, version, meter)
	if err != nil {
		s.recordError(w, r, "withdraw", err)
		return
	}
	if retained.Valid {
		w.Header().Set("Retained-Odometer-Reading-ID", retained.String())
	}
	w.WriteHeader(http.StatusNoContent)
}

type action func(context.Context, *pgxpool.Pool, pgtype.UUID, pgtype.UUID, string) error

func withdrawRecord(s server, withdraw action) archiveHandler {
	return recordAction(s, "withdraw", withdraw)
}

func (s server) actionTarget(w http.ResponseWriter, r *http.Request) (pgtype.UUID, string, bool) {
	var id pgtype.UUID
	if !readID(r, &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return pgtype.UUID{}, "", false
	}
	version, ok := s.matchVersion(w, r)
	return id, version, ok
}

func recordAction(s server, operation string, apply action) archiveHandler {
	return func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		id, version, ok := s.actionTarget(w, r)
		if !ok {
			return
		}
		if err := apply(r.Context(), s.db, actor.ID, id, version); err != nil {
			s.recordError(w, r, operation, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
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

// An omitted boolean flag defaults to false. Explicit null is only meaningful
// on optional pointers such as card_present, which the decoder clears first.
func decodeFlag(data []byte, value *bool) error {
	if string(data) == "null" {
		return errors.New("expected a boolean")
	}
	return json.Unmarshal(data, value)
}

// time.Time silently drops digits beyond nanoseconds. Check the source
// precision before the conversion so an observation cannot be rounded.
func decodeInstant(data []byte, instant *time.Time) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	if _, fraction, ok := strings.Cut(text, "."); ok && strings.IndexAny(fraction, "Z+-") > 6 {
		return errors.New("instant exceeds microsecond precision")
	}
	if err := json.Unmarshal(data, instant); err != nil {
		return err
	}
	if year := instant.UTC().Year(); year < 0 || year > 9999 {
		return errors.New("instant is outside the JSON date range in UTC")
	}
	return nil
}

const replaceSetPattern = "PUT /api/v1/measurement-sets/{id}"

func (s server) readJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if r.URL.RawQuery != "" {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return false
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Encoding") != "" {
		s.fail(r.Context(), w, http.StatusUnsupportedMediaType)
		return false
	}
	limit := int64(store.MaxRecordBytes)
	if r.Pattern == replaceSetPattern {
		limit = store.MaxMeasurementSetBytes
	}
	body, err := io.ReadAll(limitedBody(w, r.Body, limit))
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		s.fail(r.Context(), w, http.StatusRequestEntityTooLarge)
		return false
	}
	decoders := json.JoinUnmarshalers(json.UnmarshalFunc(decodeID), json.UnmarshalFunc(decodeFlag), json.UnmarshalFunc(decodeInstant))
	if err != nil || json.Unmarshal(body, target, json.RejectUnknownMembers(true), json.WithUnmarshalers(decoders)) != nil {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return false
	}
	return true
}

func (s server) recordError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	var detail validation.Error
	switch {
	case errors.Is(err, store.ErrUnauthorized):
		s.unauthorized(w, r)
	case errors.Is(err, database.ErrKeyConflict), errors.Is(err, store.ErrAccountConflict):
		s.fail(r.Context(), w, http.StatusConflict)
	case errors.Is(err, store.ErrStaleRecord):
		s.fail(r.Context(), w, http.StatusPreconditionFailed)
	case errors.Is(err, store.ErrRecordNotFound):
		s.fail(r.Context(), w, http.StatusNotFound)
	case errors.As(err, &detail):
		const status = http.StatusUnprocessableEntity
		s.write(r.Context(), w, status, errorResponse{Error: http.StatusText(status), Detail: detail.Error()})
	default:
		s.databaseError(w, r, operation, err)
	}
}
