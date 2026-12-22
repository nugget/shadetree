// Package api serves Shadetree's authenticated archive, public API reference
// and local health probe. Each request for archive data resolves its own account.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

type server struct {
	db  *pgxpool.Pool
	log *slog.Logger
}

type fleetResponse struct {
	Vehicles []vehicle.Summary `json:"vehicles"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// New returns a concurrent handler for the v1 API and GET /healthz. Supply
// the application pool checked by [store.CheckAccess] and a non-nil logger.
// The caller owns the pool and sets socket deadlines. Each API request has
// five seconds for database work. Every enabled account with a token can read
// the archive and download originals. Only members and administrators can
// create or edit records and upload files. The reference and
// OpenAPI document contain only static examples and require no token.
// The probe accepts only loopback peers
// and returns 204 if the pool can reach PostgreSQL or 503 if it cannot.
func New(db *pgxpool.Pool, logger *slog.Logger) http.Handler {
	s := server{db: db, log: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	s.reference(mux)
	for pattern, route := range s.archiveRoutes() {
		mux.HandleFunc(pattern, s.authenticated(route))
	}
	return mux
}

type archiveHandler func(http.ResponseWriter, *http.Request, store.Actor)

type archiveRoute struct {
	minimum store.Role
	handle  archiveHandler
}

// Keep the patterns enumerable so tests can compare both directions with OpenAPI.
func (s server) archiveRoutes() map[string]archiveRoute {
	return map[string]archiveRoute{
		"GET /api/v1/vehicles":      {store.Viewer, s.vehicles},
		"POST /api/v1/vehicles":     {store.Member, createRecord(s, store.CreateVehicle)},
		"GET /api/v1/vehicles/{id}": {store.Viewer, readRecord(s, store.VehicleProfile)},
		"PUT /api/v1/vehicles/{id}": {store.Member, replaceRecord(s, store.ReplaceVehicle)},

		"GET /api/v1/vehicles/{id}/odometer-readings": {store.Viewer, s.readings},
		"POST /api/v1/odometer-readings":              {store.Member, createRecord(s, store.CreateReading)},
		"GET /api/v1/odometer-readings/{id}":          {store.Viewer, readRecord(s, store.OdometerReading)},
		"PUT /api/v1/odometer-readings/{id}":          {store.Member, replaceRecord(s, store.ReplaceReading)},

		"GET /api/v1/vehicles/{id}/fuel-fills": {store.Viewer, s.fills},
		"POST /api/v1/fuel-fills":              {store.Member, createRecord(s, store.CreateFill)},
		"GET /api/v1/fuel-fills/{id}":          {store.Viewer, readRecord(s, store.FuelFill)},
		"PUT /api/v1/fuel-fills/{id}":          {store.Member, replaceRecord(s, store.ReplaceFill)},

		"POST /api/v1/media":             {store.Member, createWith(s, store.CreateMedia, s.readUpload)},
		"GET /api/v1/media/{id}":         {store.Viewer, readRecord(s, store.Media)},
		"PUT /api/v1/media/{id}":         {store.Member, replaceRecord(s, store.ReplaceMetadata)},
		"GET /api/v1/media/{id}/content": {store.Viewer, s.download},

		"GET /api/v1/vehicles/{id}/media-attachments": {store.Viewer, s.attachments},
		"POST /api/v1/media-attachments":              {store.Member, createRecord(s, store.CreateAttachment)},
		"GET /api/v1/media-attachments/{id}":          {store.Viewer, readRecord(s, store.Attachment)},
		"PUT /api/v1/media-attachments/{id}":          {store.Member, replaceRecord(s, store.ReplaceAttachment)},
	}
}

func (s server) health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !peer.Addr().IsLoopback() {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s server) authenticated(route archiveRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		actor, err := store.Authenticate(ctx, s.db, bearer(r.Header.Values("Authorization")))
		if errors.Is(err, store.ErrUnauthorized) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="shadetree"`)
			s.fail(ctx, w, http.StatusUnauthorized)
			return
		}
		if err != nil {
			s.databaseError(ctx, w, err)
			return
		}
		if !actor.Role.Allows(route.minimum) {
			s.fail(ctx, w, http.StatusForbidden)
			return
		}
		route.handle(w, r.WithContext(ctx), actor)
	}
}

// Accept exactly one credential. Reject combined header values too.
func bearer(values []string) string {
	if len(values) != 1 {
		return ""
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	token = strings.TrimLeft(token, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.ContainsAny(token, " \t\r\n,") {
		return ""
	}
	return token
}

func (s server) vehicles(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.URL.RawQuery != "" {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	list, err := store.ActiveFleet(r.Context(), s.db)
	if err != nil {
		s.databaseError(r.Context(), w, err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, fleetResponse{list})
}

func (s server) databaseError(ctx context.Context, w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if database.Unavailable(err) {
		status = http.StatusServiceUnavailable
	}
	// Driver diagnostics can contain parameter values or connection details.
	s.log.ErrorContext(ctx, "database request failed", "status", status)
	s.fail(ctx, w, status)
}

func (s server) fail(ctx context.Context, w http.ResponseWriter, status int) {
	s.write(ctx, w, status, errorResponse{http.StatusText(status)})
}

func (s server) write(ctx context.Context, w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		s.log.ErrorContext(ctx, "write response failed", "status", status)
	}
}
