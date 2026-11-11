// Package web serves Shadetree's server-rendered pages.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/store"
)

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

// maxRequestBody bounds request bodies; no page accepts one yet.
const maxRequestBody = 1 << 20

// contentSecurityPolicy allows only Shadetree's own stylesheets and images.
const contentSecurityPolicy = "default-src 'none'; style-src 'self'; img-src 'self'; " +
	"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// Store is what the pages read.
type Store interface {
	Vehicles(ctx context.Context) ([]store.Vehicle, error)
	Vehicle(ctx context.Context, id int64) (store.Vehicle, error)
	Fills(ctx context.Context, vehicleID int64) ([]store.Fill, error)
}

// Options configures the pages.
type Options struct {
	// Garage titles every page.
	Garage string
	// Location is the garage timezone, in which dates are shown.
	Location *time.Location
	// PublicHost, when set, is a host name requests may use besides
	// localhost and loopback addresses, such as the tailnet name of a proxy.
	PublicHost string
}

type app struct {
	store  Store
	opts   Options
	pages  map[string]*template.Template
	logger *slog.Logger
}

// New returns the handler for every route. It logs each request to logger
// by method, path, status, and duration.
func New(s Store, opts Options, logger *slog.Logger) (http.Handler, error) {
	a := &app{store: s, opts: opts, pages: map[string]*template.Template{}, logger: logger}
	for _, page := range []string{"fleet", "vehicle", "error"} {
		parsed, err := template.ParseFS(templateFiles, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return nil, err
		}
		a.pages[page] = parsed
	}
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", a.fleet)
	mux.HandleFunc("GET /vehicles/{id}", a.vehicle)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

	var handler http.Handler = mux
	handler = http.NewCrossOriginProtection().Handler(handler)
	handler = http.MaxBytesHandler(handler, maxRequestBody)
	handler = allowedHost(handler, opts.PublicHost)
	handler = securityHeaders(handler)
	return logRequests(handler, logger), nil
}

func (a *app) fleet(w http.ResponseWriter, r *http.Request) {
	page, err := a.fleetPage(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "fleet", page)
}

func (a *app) vehicle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		a.notFound(w, r)
		return
	}
	page, err := a.vehiclePage(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "vehicle", page)
}

type errorPage struct {
	Garage, Title, Message string
}

func (a *app) notFound(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusNotFound, "error", errorPage{
		Garage: a.opts.Garage, Title: "Not found", Message: "There is no such vehicle.",
	})
}

func (a *app) serverError(w http.ResponseWriter, r *http.Request, err error) {
	a.logger.ErrorContext(r.Context(), "page failed", "path", r.URL.Path, "error", err)
	a.render(w, r, http.StatusInternalServerError, "error", errorPage{
		Garage: a.opts.Garage, Title: "Something went wrong", Message: "The page could not be shown.",
	})
}

// render executes a page into a buffer first, so a template error becomes
// a plain 500 rather than half a page.
func (a *app) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	var body bytes.Buffer
	if err := a.pages[page].ExecuteTemplate(&body, "layout", data); err != nil {
		a.logger.ErrorContext(r.Context(), "render failed", "page", page, "error", err)
		http.Error(w, "The page could not be shown.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := body.WriteTo(w); err != nil {
		a.logger.DebugContext(r.Context(), "write response failed", "page", page, "error", err)
	}
}

// allowedHost refuses a request whose Host is not localhost, a loopback
// address, or publicHost. The pages have no sign-in yet, so a site that
// rebinds its own name to 127.0.0.1 must not be able to read them from a
// browser.
func allowedHost(next http.Handler, publicHost string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		ip := net.ParseIP(host)
		allowed := strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback()) ||
			(publicHost != "" && strings.EqualFold(host, publicHost))
		if !allowed {
			http.Error(w, "This server does not answer to that host name.", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// statusRecorder remembers the status a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	if s.status == 0 {
		s.status = status
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// logRequests logs each request without its query string or body.
func logRequests(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		logger.InfoContext(r.Context(), "http request", "method", r.Method, "path", r.URL.Path,
			"status", recorder.status, "duration_ms", time.Since(start).Milliseconds())
	})
}
