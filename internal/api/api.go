// Package api serves Shadetree's authenticated HTTP routes. Every request
// resolves its own account. The fleet list is available to all active users.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

type server struct {
	db     *pgxpool.Pool
	writer *pgxpool.Pool
	log    *slog.Logger
}

// New returns a concurrent handler for the v1 API. Supply a checked reader
// pool and a non-nil logger. A nil writer exposes only the fleet list.
// Pass a pool checked by [store.CheckWriter] to enable administrator routes.
// The caller owns the pools and sets socket deadlines. Each request has
// five seconds for all database work.
func New(db, writer *pgxpool.Pool, logger *slog.Logger) http.Handler {
	s := server{db: db, writer: writer, log: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/vehicles", s.authenticated(s.vehicles))
	if writer != nil {
		mux.HandleFunc("POST /api/v1/vehicles", s.admin(s.createVehicle))
		mux.HandleFunc("GET /api/v1/vehicles/{id}", s.admin(s.vehicleProfile))
		mux.HandleFunc("PUT /api/v1/vehicles/{id}", s.admin(s.replaceVehicle))
	}
	return mux
}

func (s server) admin(next func(http.ResponseWriter, *http.Request, store.Actor)) http.HandlerFunc {
	return s.authenticated(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		if !actor.IsAdmin {
			s.fail(r.Context(), w, http.StatusForbidden)
			return
		}
		next(w, r, actor)
	})
}

func (s server) authenticated(next func(http.ResponseWriter, *http.Request, store.Actor)) http.HandlerFunc {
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
		next(w, r.WithContext(ctx), actor)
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
	s.write(r.Context(), w, http.StatusOK, struct {
		Vehicles []vehicle.Summary `json:"vehicles"`
	}{list})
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
	s.write(ctx, w, status, struct {
		Error string `json:"error"`
	}{http.StatusText(status)})
}

func (s server) write(ctx context.Context, w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		s.log.ErrorContext(ctx, "write response failed", "status", status)
	}
}
