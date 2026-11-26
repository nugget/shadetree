// Package web serves Shadetree's server-rendered, read-only pages: the fleet
// and each vehicle's fuel log with its fuel economy.
//
// [New] builds a single [http.Handler] for every route. It reads vehicles and
// fills through a [Store], which [store.Store] implements, and takes the garage
// name, timezone, and public host from [Options]. Templates and stylesheets are embedded in
// the binary, so the handler needs no files at run time.
//
// # Routes
//
//	GET /               the fleet
//	GET /vehicles/{id}  one vehicle's fuel log
//	GET /static/{file}  the embedded stylesheets
//
// GET routes also answer HEAD. The fleet lists every vehicle the Store
// returns, in its order, with the number of fills, the date of the latest
// fill by time, the highest odometer reading, and overall economy. A vehicle's
// page shows its fill, volume, and cost totals and overall economy, then its
// fills in reverse of the odometer order the Store returns, so the highest
// reading, normally the newest fill, comes first. A vehicle ID that is not a positive integer, or that the Store reports as
// [store.ErrNotFound], gets a 404 error page. Any other path gets the plain-text
// 404 of [http.ServeMux], and another method on a known path gets 405.
//
// # Values
//
// Values are shown in the vehicle's own distance and volume units and are
// never converted. Volumes and unit prices show three decimal places, rounded
// half up from their stored 10^-4 scale; costs show two decimal places from
// integer cents, without a currency symbol. An unknown unit price or cost
// shows an em dash, and the cost total counts only known costs, so it is 0.00
// when none is known. Economy comes from [fuel.Compute] and [fuel.Overall], so
// a fill has it only at a full fill with a baseline; it shows two decimal
// places, a fill without it shows blank, and a vehicle without any shows an
// em dash. Fill times are shown to the minute in [Options.Location], without
// the time of day when it is midnight there, as it is for sources that record
// only a date. Notes are escaped plain text that keeps its line breaks.
//
// # Security
//
// There is no sign-in before M3. The handler therefore answers only requests
// whose Host is localhost, a loopback IP address, or [Options.PublicHost] when
// set, and refuses others with 421 Misdirected Request, so a web site that
// rebinds its own host name to an address that reaches Shadetree cannot read
// the fleet through a visitor's browser. This complements, and does not
// replace, keeping serve on a loopback address or behind a tailnet-only
// reverse proxy. Every response, including refusals and errors, carries
// X-Content-Type-Options: nosniff, Referrer-Policy: same-origin, and a
// Content-Security-Policy that allows only Shadetree's own stylesheets and
// images, submits forms only to Shadetree, and forbids framing. Cross-origin
// unsafe requests are refused with 403 by [http.CrossOriginProtection], and
// request bodies are capped at 1 MiB, though no route accepts one yet.
//
// # Logging and errors
//
// The handler logs one "http request" event at Info level per request, with
// its method, path without the query string, status, and duration_ms; refused
// requests are logged too. A Store error is logged at Error level as "page
// failed", with the path and the error, and shown to the browser only as a
// generic 500 page. A template failure is logged at Error level as "render
// failed" and answered with a plain 500 before any of the page is written. A
// failure to write a rendered page, usually a client that went away, is
// logged only at Debug level as "write response failed".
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

// maxRequestBody bounds request bodies in bytes. No page accepts one yet;
// the limit is in place before the first form arrives.
const maxRequestBody = 1 << 20

// contentSecurityPolicy allows only Shadetree's own stylesheets and images.
// form-action is already restricted so the first form needs no policy change.
const contentSecurityPolicy = "default-src 'none'; style-src 'self'; img-src 'self'; " +
	"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// Store is the read access the pages need; [store.Store] implements it. The
// handler passes each request's context to every call, and it is safe for
// concurrent requests when the Store is safe for concurrent use. The fleet
// page calls Fills once per vehicle.
//
// Vehicles returns the vehicles to list, in display order, and should leave
// out deleted ones. Vehicle returns one vehicle, or an error matching
// [store.ErrNotFound] under [errors.Is] for a missing or deleted vehicle,
// which the handler shows as a 404 page. Fills returns a vehicle's fills that
// are not deleted, in nondecreasing odometer order, as the fuel package's
// economy calculation requires; a vehicle without fills returns no fills and
// no error. Any other error becomes a 500 page.
type Store interface {
	Vehicles(ctx context.Context) ([]store.Vehicle, error)
	Vehicle(ctx context.Context, id int64) (store.Vehicle, error)
	Fills(ctx context.Context, vehicleID int64) ([]store.Fill, error)
}

// Options configures the pages.
type Options struct {
	// Garage names the garage in every page's title and header. It is shown
	// as given; New supplies no default when it is empty.
	Garage string
	// Location is the garage timezone, in which fill dates are shown. It must
	// not be nil: New does not check it, and showing a fill's date with a nil
	// Location panics.
	Location *time.Location
	// PublicHost, when set, is a host name requests may use besides
	// localhost and loopback addresses, such as the tailnet name of a proxy.
	PublicHost string
}

// app holds what the handlers share. It is not modified after New returns,
// so concurrent requests need no locking. pages holds one template set per
// page, keyed by page name: each is parsed with its own copy of the layout
// because every page defines the same "content" template.
type app struct {
	store  Store
	opts   Options
	pages  map[string]*template.Template
	logger *slog.Logger
}

// New returns the handler for every route described in the package
// documentation. It parses the embedded templates once; an error means they
// are malformed, a defect in the build rather than in configuration, and is
// not a sentinel. s and logger must not be nil, nor may opts.Location. New
// does not call s; the handler calls it on each page request.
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

// errorPage is the data for the error template. Its message is fixed text
// chosen by the handler, never an error's text, which may describe the
// database.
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

// securityHeaders sets its headers before calling next, so they apply to
// every response, including the refusals and errors of inner handlers.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// statusRecorder remembers the status a handler wrote, for the request log.
// A Write without a WriteHeader records 200, as net/http sends. A handler
// that writes nothing at all leaves the status 0. Unwrap lets
// [http.ResponseController] reach the underlying writer.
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
