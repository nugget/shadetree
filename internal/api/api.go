// Package api serves Shadetree's JSON API under /api/v1/ to clients that
// authenticate with an API token.
//
// # Routes
//
//	GET    /api/v1/whoami             the authenticated user and token
//	GET    /api/v1/vehicles           every vehicle that has not been deleted
//	POST   /api/v1/vehicles           create a vehicle
//	GET    /api/v1/vehicles/{id}      one vehicle
//	PUT    /api/v1/vehicles/{id}      replace a vehicle
//	DELETE /api/v1/vehicles/{id}      delete a vehicle
//	GET    /api/v1/version            the running build and when the server started
//	GET    /api/v1/work-records       work records, optionally ?vehicle_id=N
//	POST   /api/v1/work-records       create a work record
//	GET    /api/v1/work-records/{id}  one work record
//	PUT    /api/v1/work-records/{id}  replace a work record, lines included
//	DELETE /api/v1/work-records/{id}  delete a work record
//
// GET routes also answer HEAD. An unknown path gets 404 and another method
// on a known path gets 405, both as the plain text that [http.ServeMux]
// writes, but only after authentication succeeds.
//
// # Work records
//
// A work record is an object with the keys id, vehicle_id, status, kind,
// occurred_on, odometer, description, vendor, invoice_number, cost_cents,
// notes, details, lines, import_source, created_at, and updated_at. Each
// line has kind, description, part_number, quantity, unit, cost_cents, and
// job. [store.WorkRecord] says what each holds. occurred_on is a date as
// YYYY-MM-DD, quantity is a number, details is an object, and occurred_on,
// odometer, cost_cents, quantity, and import_source are null when
// unrecorded. GET /api/v1/work-records answers {"work_records": [...]},
// ordered as [store.Store.WorkRecords] orders them, every vehicle's unless
// vehicle_id names one; the other routes answer with the record itself.
//
// POST and PUT take a record without id, import_source, created_at, and
// updated_at, as Content-Type application/json. A missing key means
// unrecorded, or the default that [store.WorkRecordInput] gives, and a
// quantity may also be a string. PUT replaces the whole record, lines
// included, and may move it to another vehicle; the last write wins. POST
// answers 201 with a Location header naming the new record, PUT 200, and
// DELETE 204 with no body. Each write records the authenticated user and an
// event holding the record before and after, as package store describes.
//
// A body that is not one JSON object of that shape, has an unknown key, or
// breaks a rule gets 400 with {"error":"invalid_request","detail":"..."},
// where detail names the field and the problem, such as "occurred_on: is
// required when status is done", without repeating the value. A body of
// another media type gets 415 with {"error":"unsupported_media_type"}, and
// one over 1 MiB gets 413 with {"error":"too_large"}. An ID that names no
// record, or a deleted one, gets 404 with {"error":"not_found"}, and a
// change to an imported record gets 409 with {"error":"read_only"}.
//
// # Vehicles
//
// A vehicle is an object with the keys id, name, model_year, make, model,
// vin, plate, distance_unit, volume_unit, in_service_on, acquired_on,
// acquired_odometer, retired_on, details, notes, import_source, created_at,
// and updated_at. [store.Vehicle] says what each holds. The dates are
// YYYY-MM-DD, details is an object, and model_year, the dates,
// acquired_odometer, and import_source are null when unrecorded. GET
// /api/v1/vehicles answers {"vehicles": [...]}, ordered as
// [store.Store.Vehicles] orders them; the other routes answer with the
// vehicle itself.
//
// POST and PUT take a vehicle without id, import_source, created_at, and
// updated_at. [store.VehicleInput] gives the rules: name, distance_unit, and
// volume_unit are required, and a VIN that another vehicle has gets 400.
// Otherwise vehicles are written as work records are, with the same status
// codes and errors. Deleting a vehicle leaves its fuel logs and work records
// in place.
//
// # Authentication
//
// Every request, to any path, must carry exactly one Authorization header
// of the form "Bearer TOKEN", with the scheme in any case. A request without
// one, or whose token [Authenticator] refuses with an error wrapping
// [account.ErrInvalidToken], gets 401 with the JSON body
// {"error":"unauthorized"} and a WWW-Authenticate: Bearer header, whatever
// the reason, so a client learns nothing about the tokens that exist. When
// the Authenticator fails for another reason, such as an unreachable
// database, the request is answered as a failed route is, under Responses,
// and never with 401. Any valid token may use every route.
//
// # Responses
//
// Bodies are JSON objects with snake_case keys, and times are RFC 3339 in
// UTC. A failure gets an object with one "error" key holding a short code,
// never the cause. When a request's database work fails, in authentication
// or in a route, the request gets 503 with {"error":"unavailable"} if
// [database.Unavailable] reports an outage, such as a lost connection or a
// passed deadline, and 500 with {"error":"internal_error"} otherwise. A
// refused request's object may add a "detail" key, as under Work records.
// Every response carries Cache-Control: no-store, X-Content-Type-Options:
// nosniff, Referrer-Policy: no-referrer, and a Content-Security-Policy that
// allows nothing. Request bodies are capped at 1 MiB.
//
// # Logging
//
// The handler logs one "api request" event at Info level per request, with
// its method, path without the query string, status, and duration_ms, plus
// the user and the token's public ID when it authenticated. A refused token
// is logged at Warn level as "api authentication refused" with the reason,
// which names at most the token's public ID. Neither the Authorization
// header nor any token secret is ever logged. A failure of a request's
// database work, in authentication or in a route, is logged at Error level
// as "api request failed" with the error.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/buildinfo"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/store"
)

// requestTimeout bounds each request's database work, authentication
// included, inside the server's write timeout so the response still gets
// written.
const requestTimeout = 10 * time.Second

// maxRequestBody bounds request bodies in bytes.
const maxRequestBody = 1 << 20

// Authenticator checks a presented token; [account.Service] implements it.
// Authenticate returns an error wrapping [account.ErrInvalidToken] for a
// token it refuses, and any other error when it cannot decide, which the
// handler answers as an outage or a fault by [database.Unavailable].
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (account.Principal, error)
}

// Store is the record access the routes need; [store.Store] implements it,
// and its methods document what each returns. The handler relies on the
// vehicle and work record methods returning [store.ErrNotFound],
// [store.ErrReadOnly], and *[store.ValidationError] as [store.Store]'s do.
type Store interface {
	Vehicles(ctx context.Context) ([]store.Vehicle, error)
	Vehicle(ctx context.Context, id int64) (store.Vehicle, error)
	CreateVehicle(ctx context.Context, actor int64, in store.VehicleInput) (store.Vehicle, error)
	ReplaceVehicle(ctx context.Context, actor, id int64, in store.VehicleInput) (store.Vehicle, error)
	DeleteVehicle(ctx context.Context, actor, id int64) error
	WorkRecords(ctx context.Context, vehicleID int64) ([]store.WorkRecord, error)
	WorkRecord(ctx context.Context, id int64) (store.WorkRecord, error)
	CreateWorkRecord(ctx context.Context, actor int64, in store.WorkRecordInput) (store.WorkRecord, error)
	ReplaceWorkRecord(ctx context.Context, actor, id int64, in store.WorkRecordInput) (store.WorkRecord, error)
	DeleteWorkRecord(ctx context.Context, actor, id int64) error
}

// Options describes the running server, which GET /api/v1/version reports
// as given.
type Options struct {
	// Build is the running binary's identity, usually [buildinfo.Read].
	Build buildinfo.Info
	// StartedAt is when the server started. It is reported in UTC to the
	// second, and left out when zero.
	StartedAt time.Time
}

// handler holds what the routes share. It is not modified after New
// returns, so concurrent requests need no locking.
type handler struct {
	auth    Authenticator
	store   Store
	logger  *slog.Logger
	release versionResponse
}

// New returns the handler for every route described in the package
// documentation, to be mounted at /api/, with opts describing the running
// server. It returns an error when auth, s, or logger is nil; a non-nil
// interface holding a nil pointer is not detected. The handler is safe for
// concurrent requests when auth and s are.
func New(auth Authenticator, s Store, opts Options, logger *slog.Logger) (http.Handler, error) {
	switch {
	case auth == nil:
		return nil, errors.New("nil Authenticator")
	case s == nil:
		return nil, errors.New("nil Store")
	case logger == nil:
		return nil, errors.New("nil logger")
	}
	h := &handler{auth: auth, store: s, logger: logger,
		release: versionResponse{Info: opts.Build, StartedAt: opts.StartedAt.UTC().Truncate(time.Second)}}
	mux := http.NewServeMux()
	for pattern, route := range h.routes() {
		mux.HandleFunc(pattern, route)
	}

	var next http.Handler = mux
	next = h.authenticate(next)
	next = http.MaxBytesHandler(next, maxRequestBody)
	next = securityHeaders(next)
	return h.logRequests(next), nil
}

// routes returns every route in the package documentation by its
// [http.ServeMux] pattern. New registers exactly these, and the tests send
// each one without a token.
func (h *handler) routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/v1/whoami":               h.whoami,
		"GET /api/v1/vehicles":             h.listVehicles,
		"POST /api/v1/vehicles":            h.createVehicle,
		"GET /api/v1/vehicles/{id}":        h.getVehicle,
		"PUT /api/v1/vehicles/{id}":        h.replaceVehicle,
		"DELETE /api/v1/vehicles/{id}":     h.deleteVehicle,
		"GET /api/v1/version":              h.version,
		"GET /api/v1/work-records":         h.listWorkRecords,
		"POST /api/v1/work-records":        h.createWorkRecord,
		"GET /api/v1/work-records/{id}":    h.getWorkRecord,
		"PUT /api/v1/work-records/{id}":    h.replaceWorkRecord,
		"DELETE /api/v1/work-records/{id}": h.deleteWorkRecord,
	}
}

// versionResponse is the body of GET /api/v1/version: the build identity
// that `shadetree version` prints, with the same keys, and when the server
// started.
type versionResponse struct {
	buildinfo.Info
	StartedAt time.Time `json:"started_at,omitzero"`
}

func (h *handler) version(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, r, http.StatusOK, h.release)
}

// whoamiResponse is the body of GET /api/v1/whoami.
type whoamiResponse struct {
	User  userJSON  `json:"user"`
	Token tokenJSON `json:"token"`
}

type userJSON struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Admin       bool   `json:"admin"`
}

type tokenJSON struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (h *handler) whoami(w http.ResponseWriter, r *http.Request) {
	p := principal(r.Context())
	h.writeJSON(w, r, http.StatusOK, whoamiResponse{
		User:  userJSON{Username: p.Username, DisplayName: p.DisplayName, Admin: p.Admin},
		Token: tokenJSON{ID: p.TokenPublicID, Name: p.TokenName, CreatedAt: p.TokenCreatedAt.UTC(), ExpiresAt: p.TokenExpiresAt.UTC()},
	})
}

// errorResponse is the body of every failure this package writes. Detail
// explains a refused request and never repeats the client's values.
type errorResponse struct {
	Error  string `json:"error"`
	Detail string `json:"detail,omitempty"`
}

// fail answers a request whose database work failed, in authentication or in
// a route, after logging err at Error level as "api request failed": 503
// {"error":"unavailable"} when [database.Unavailable] says the database could
// not be reached or did not answer in time, and 500 {"error":"internal_error"}
// for any other failure.
func (h *handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	h.logger.ErrorContext(r.Context(), "api request failed", "path", r.URL.Path, "error", err)
	if database.Unavailable(err) {
		h.writeJSON(w, r, http.StatusServiceUnavailable, errorResponse{Error: "unavailable"})
		return
	}
	h.writeJSON(w, r, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
}

// writeJSON writes body as the response with status. A body that cannot be
// encoded is a programming error and gets a plain 500; a failure to write,
// usually a client that went away, is logged only at Debug level.
func (h *handler) writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	encoded, err := json.Marshal(body)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "api request failed", "path", r.URL.Path, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write(append(encoded, '\n')); err != nil {
		h.logger.DebugContext(r.Context(), "write response failed", "path", r.URL.Path, "error", err)
	}
}

// authenticate admits only requests with a token that Authenticate accepts,
// and passes the [account.Principal] on in the request's context.
func (h *handler) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			h.refuse(w, r, "no bearer token")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		p, err := h.auth.Authenticate(ctx, token)
		cancel()
		if errors.Is(err, account.ErrInvalidToken) {
			h.refuse(w, r, err.Error())
			return
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if info, ok := r.Context().Value(requestInfoKey{}).(*requestInfo); ok {
			info.user, info.token = p.Username, p.TokenPublicID
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

// refuse answers 401 and logs why, at Warn level.
func (h *handler) refuse(w http.ResponseWriter, r *http.Request, reason string) {
	h.logger.WarnContext(r.Context(), "api authentication refused", "path", r.URL.Path, "reason", reason)
	w.Header().Set("WWW-Authenticate", `Bearer realm="shadetree"`)
	h.writeJSON(w, r, http.StatusUnauthorized, errorResponse{Error: "unauthorized"})
}

// bearerToken returns the token from the request's one Authorization
// header, or false when there is not exactly one header of the form
// "Bearer TOKEN" with a nonempty token and no other spaces.
func bearerToken(r *http.Request) (string, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}

type principalKey struct{}

// principal returns the request's authenticated principal. Every route runs
// behind authenticate, so it is always present.
func principal(ctx context.Context) account.Principal {
	p, _ := ctx.Value(principalKey{}).(account.Principal)
	return p
}

// securityHeaders sets the headers every response carries.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Cache-Control", "no-store")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// requestInfo carries what authenticate learns to the request log.
type requestInfo struct {
	user, token string
}

type requestInfoKey struct{}

// logRequests logs each request once it is answered.
func (h *handler) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &requestInfo{}
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r.WithContext(context.WithValue(r.Context(), requestInfoKey{}, info)))
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		attrs := []any{"method", r.Method, "path", r.URL.Path, "status", status, "duration_ms", time.Since(start).Milliseconds()}
		if info.token != "" {
			attrs = append(attrs, "user", info.user, "token", info.token)
		}
		h.logger.InfoContext(r.Context(), "api request", attrs...)
	})
}

// statusRecorder remembers the status a handler writes.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets [http.ResponseController] reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
