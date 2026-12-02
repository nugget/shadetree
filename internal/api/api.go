// Package api serves Shadetree's JSON API under /api/v1/. Scripts and curl
// use it today, and the web UI and phone clients will be built on it, so
// every record the garage keeps becomes reachable here before it gets a
// page.
//
// This package is the server: it authenticates each request, bounds it,
// logs it, and hands it to a resource package's routes, such as
// [github.com/nugget/shadetree/internal/api/vehicles]. What every route
// shares, from strict request bodies to error codes, is in
// [github.com/nugget/shadetree/internal/api/httpjson]. Two routes live here
// because they describe the server rather than a record: whoami names the
// token's user, and version the running build.
//
// # Authentication
//
// Every request needs a bearer token, even one for a path that doesn't
// exist, so a client without one learns nothing about the API's shape. A
// refusal never says why; the log does, naming at most the token's public
// ID. For now, any valid token may use every route.
//
// # Limits
//
// A request's database work, authentication included, gets 10 seconds, so
// it ends well inside the server's write timeout and a stalled database
// still gets the client an answer. Bodies are capped at 1 MiB, far beyond
// any record a person enters, except an upload's, which is a whole file of
// up to [attachment.MaxBytes]. An upload or a download gets minutes to move
// its bytes, which the server's own timeouts would cut off.
//
// # Responses and logs
//
// Responses are never cached and can't run as content in a browser, since
// they hold the garage's records. Each request is logged once, with its
// user and token's public ID once authenticated, but never the
// Authorization header or a body: bodies carry VINs, plates, and notes.
package api

import (
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"time"

	"github.com/nugget/shadetree/internal/api/attachments"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/api/readings"
	"github.com/nugget/shadetree/internal/api/registrations"
	"github.com/nugget/shadetree/internal/api/vehicles"
	"github.com/nugget/shadetree/internal/api/workrecords"
	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/buildinfo"
	"github.com/nugget/shadetree/internal/files"
)

// Store is the record access the routes need, which
// [github.com/nugget/shadetree/internal/store.Store] provides. Each resource
// package declares the part it uses.
type Store interface {
	vehicles.Store
	workrecords.Store
	registrations.Store
	attachments.Store
	readings.Store
}

// Options describes the running server: what GET /api/v1/version reports,
// and where it keeps files.
type Options struct {
	// Build is the running binary's identity, usually [buildinfo.Read].
	Build buildinfo.Info
	// StartedAt is when the server started. It is reported in UTC to the
	// second, and left out when zero.
	StartedAt time.Time
	// Files is the file store that uploads go into and downloads come
	// from, or nil when the server keeps no files, as when serve runs
	// without SHADETREE_DATA_DIR.
	Files *files.Store
}

// handler holds what the routes share. It is not modified after New
// returns, so concurrent requests need no locking.
type handler struct {
	auth    Authenticator
	store   Store
	files   *files.Store
	out     httpjson.Responder
	logger  *slog.Logger
	release versionResponse
}

// New returns the handler for the whole API, to be mounted at /api/, with
// opts describing the running server. It returns an error when auth, s, or
// logger is nil; a non-nil interface holding a nil pointer is not detected.
// The handler is safe for concurrent requests when auth and s are.
func New(auth Authenticator, s Store, opts Options, logger *slog.Logger) (http.Handler, error) {
	switch {
	case auth == nil:
		return nil, errors.New("nil Authenticator")
	case s == nil:
		return nil, errors.New("nil Store")
	case logger == nil:
		return nil, errors.New("nil logger")
	}
	h := &handler{auth: auth, store: s, files: opts.Files, out: httpjson.NewResponder(logger), logger: logger,
		release: versionResponse{Info: opts.Build, StartedAt: opts.StartedAt.UTC().Truncate(time.Second)}}
	mux := http.NewServeMux()
	for pattern, route := range h.routes() {
		mux.Handle(pattern, http.MaxBytesHandler(route, bodyLimit(pattern)))
	}

	var next http.Handler = mux
	next = h.authenticate(next)
	next = withDeadline(next, requestTimeout)
	next = securityHeaders(next)
	return h.logRequests(next), nil
}

// bodyLimit is the most bytes a request to the route at pattern may send:
// a whole file to the upload route, and maxRequestBody to every other.
func bodyLimit(pattern string) int64 {
	if pattern == attachments.UploadRoute {
		return attachment.MaxBytes
	}
	return maxRequestBody
}

// routes returns every route by its [http.ServeMux] pattern: this package's
// own and each resource package's. New registers exactly these, and the
// tests send each one without a token.
func (h *handler) routes() map[string]http.HandlerFunc {
	routes := map[string]http.HandlerFunc{
		"GET /api/v1/whoami":  h.whoami,
		"GET /api/v1/version": h.version,
	}
	maps.Copy(routes, vehicles.Routes(h.store, h.out))
	maps.Copy(routes, workrecords.Routes(h.store, h.out))
	maps.Copy(routes, registrations.Routes(h.store, h.out))
	maps.Copy(routes, attachments.Routes(h.store, h.files, h.out))
	maps.Copy(routes, readings.Routes(h.store, h.files, h.out))
	return routes
}
