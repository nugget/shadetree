// Package httpjson holds the conventions every API route shares, so a client
// meets the same rules everywhere and a new resource can't drift from them.
//
// Requests and responses are JSON. A request body must be exactly what its
// route expects: one object, keys in their exact case, each key once, valid
// UTF-8. A misspelled or miscased key would otherwise be dropped without a
// word, and a repeated one would keep whichever value came last, and either
// way the client would believe it had saved something it hadn't.
//
// A failure is an [ErrorBody]: a short code a client can act on, and for a
// refused request a detail that names the field and the problem. Neither
// ever repeats a value the client sent, so both are safe to log and to show,
// even when a body carries a VIN or a plate. A detail does name keys: a
// field by its key, and an unknown key as the client wrote it. It names no
// key inside a record's details or a reading's result, whose keys are the
// client's data. The codes are:
//
//   - invalid_request (400): the body or a value breaks a rule; detail says which.
//   - not_found (404): no such record, or it was deleted.
//   - read_only (409): an importer owns the record until its source cuts over.
//   - too_large (413) and unsupported_media_type (415): the body itself.
//   - unauthorized (401): set by the server; it never says why.
//   - no_file_store (501): the server keeps no files, so it can't store,
//     send, or attach one.
//   - unavailable (503): the database can't be reached now; try again later.
//   - internal_error (500): anything else, which the server logs.
package httpjson

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/store"
)

// ErrorBody is the body of every failure. Error is the code a client acts
// on, and Detail says what to fix without repeating the client's values.
type ErrorBody struct {
	Error  string `json:"error"`
	Detail string `json:"detail,omitempty"`
}

// Responder answers requests the same way for every route, and logs what a
// failure's code doesn't tell the client. Make one with [NewResponder]; it
// holds no state beyond its logger, so it is safe for concurrent use.
type Responder struct {
	logger *slog.Logger
}

// NewResponder returns a Responder that logs to logger, which must not be
// nil.
func NewResponder(logger *slog.Logger) Responder { return Responder{logger: logger} }

// JSON writes body as the response with status. A body that can't be
// encoded is a programming error and gets a plain 500. A failed write
// usually means the client went away, so it is logged only at Debug level.
func (o Responder) JSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	encoded, err := json.Marshal(body)
	if err != nil {
		o.logger.ErrorContext(r.Context(), "api request failed", "path", r.URL.Path, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write(append(encoded, '\n')); err != nil {
		o.logger.DebugContext(r.Context(), "write response failed", "path", r.URL.Path, "error", err)
	}
}

// Error answers a store method's error: [store.ErrNotFound] as not_found,
// [store.ErrReadOnly] as read_only, a *[check.Error] as
// invalid_request with its field and problem, and anything else as
// [Responder.Fail] does.
func (o Responder) Error(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *check.Error
	switch {
	case errors.Is(err, store.ErrNotFound):
		o.NotFound(w, r)
	case errors.Is(err, store.ErrReadOnly):
		o.JSON(w, r, http.StatusConflict, ErrorBody{Error: "read_only",
			Detail: "imported records change only through their importer"})
	case errors.As(err, &invalid):
		o.Invalid(w, r, invalid.Error())
	default:
		o.Fail(w, r, err)
	}
}

// Fail answers a request whose database work failed, after logging err as
// "api request failed". The client hears only whether retrying could help:
// unavailable when [database.Unavailable] judges it an outage, and
// internal_error otherwise. The cause stays in the log, since it can name
// the database.
func (o Responder) Fail(w http.ResponseWriter, r *http.Request, err error) {
	o.logger.ErrorContext(r.Context(), "api request failed", "path", r.URL.Path, "error", err)
	if database.Unavailable(err) {
		o.JSON(w, r, http.StatusServiceUnavailable, ErrorBody{Error: "unavailable"})
		return
	}
	o.JSON(w, r, http.StatusInternalServerError, ErrorBody{Error: "internal_error"})
}

// Cleanup logs err, when it is not nil, as "api cleanup failed": a failure
// to release something, such as a file, once the request needed it no
// more. The client's answer doesn't depend on it, so the client isn't told.
func (o Responder) Cleanup(r *http.Request, err error) {
	if err != nil {
		o.logger.WarnContext(r.Context(), "api cleanup failed", "path", r.URL.Path, "error", err)
	}
}

// Invalid answers invalid_request with detail, which must not repeat the
// client's values.
func (o Responder) Invalid(w http.ResponseWriter, r *http.Request, detail string) {
	o.JSON(w, r, http.StatusBadRequest, ErrorBody{Error: "invalid_request", Detail: detail})
}

// NoFileStore answers no_file_store, for a route that needs the file store
// on a server that keeps no files.
func (o Responder) NoFileStore(w http.ResponseWriter, r *http.Request) {
	o.JSON(w, r, http.StatusNotImplemented, ErrorBody{Error: "no_file_store", Detail: "this server keeps no files"})
}

// NotFound answers not_found.
func (o Responder) NotFound(w http.ResponseWriter, r *http.Request) {
	o.JSON(w, r, http.StatusNotFound, ErrorBody{Error: "not_found"})
}

// List is a collection's body: items under key, and an empty array rather
// than null when there are none, so a client can always range over it.
func List[T any](key string, items []T) map[string][]T {
	if items == nil {
		items = []T{}
	}
	return map[string][]T{key: items}
}
