// Package web serves Shadetree's server-rendered pages to signed-in
// browsers: the fleet, and each vehicle's records, paperwork, and fuel log,
// so a person can check what Shadetree holds against the paper it came
// from. It also serves the pages that sign people in and out, and a health
// check.
//
// [New] builds a single [http.Handler] for every route. It reads records
// and the site's settings through a [Store], which [store.Store]
// implements, and stored files through the [files.Store] in [Options],
// signs people in through [Accounts], which [account.Service] implements,
// and takes the timezone from Options. Templates and stylesheets are
// embedded in the binary, so the handler needs no files of its own at run
// time.
//
// # Routes
//
//	GET /                    the fleet
//	GET /vehicles/{id}       a vehicle: its records, paperwork, and fuel log
//	GET /work-records/{id}   a work record, its lines, and its paperwork
//	GET /registrations/{id}  a registration and its paperwork
//	GET /attachments/{id}    an attached file beside its readings
//	GET /files/{sha256}      a stored file's bytes
//	GET /settings            the site's name and logo, for an administrator
//	                         to change, which POSTs to itself
//	GET /logo                the site's logo
//	GET /signin              the sign-in form, which POSTs to itself
//	POST /signout            ends the browser's session
//	GET /password            a password link's form, which POSTs to itself
//	GET /static/{file}       the embedded stylesheets
//	GET /healthz             "ok" when the database answers, else 503
//
// Only the sign-in, sign-out, and password routes, the stylesheets, the
// logo, and the health check answer without a session, and only an
// administrator's session reaches the settings, which answer anyone else
// with a 403 page. Every other request, including one for a page that does
// not exist, is sent to sign in first, with a 303 to GET /signin that
// carries the page asked for in its next parameter when the request was a
// GET or HEAD. Signing in sends the browser on there, when it
// is a path on this site, or to the fleet.
//
// GET /healthz answers 200 with the plain-text body "ok" when [Store.Ping]
// succeeds within 2 seconds, and 503 with "unavailable" otherwise. It says
// nothing else about the failure, which it logs at Warn level as "health
// check failed".
//
// GET routes also answer HEAD. The fleet lists every vehicle the Store
// returns, in its order, with the number of fills, the date of the latest
// fill by time, the highest odometer reading, and overall economy. A vehicle's
// page shows what the vehicle record holds, its work records and
// registrations in the Store's order with a count of each one's files, and
// its own files. Then come its fill, volume, and cost totals and overall
// economy, and its fills in reverse of the odometer order the Store returns,
// so the highest reading, normally the newest fill, comes first. A work
// record's page adds up its lines' costs and says whether they match its
// total, since an invoice whose lines don't add up was misread somewhere.
// An attachment's page shows its file, a PDF in a frame and an image
// inline, beside every reading of the file, oldest first: OCR text as text,
// and any other result as indented JSON, each with the prompt its reader
// was given. A record ID that is not a positive integer in canonical decimal
// form, without a sign or leading zeros, or that the Store reports as
// [store.ErrNotFound], gets a 404 error page, so each record has exactly one
// URL. So does a file that is not stored, or any file when Options.Files is
// nil. A static file name that does not
// exist, and the bare /static/ directory, get the plain-text 404 of
// [http.ServeMux]; there are no directory listings. Once signed in, any
// other path gets that plain-text 404 too, and another method on a known
// path gets 405.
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
// A session lives in a cookie named __Host-shadetree that is Secure,
// HttpOnly, and SameSite=Lax. Browsers keep a Secure cookie only from an
// HTTPS site, though most also take one from localhost or a loopback
// address, so a deployment serves the pages through an HTTPS proxy. Each
// page renews the cookie to the session's end, which [Accounts.Session]
// moves as the session is used.
// Sign-in attempts are throttled per client address and per username, and
// the client address is the connection's, since no forwarded header is
// trusted: behind a proxy, every attempt shares the proxy's. A password
// link's secret travels in the query string, which the request log leaves
// out, and in the form it posts.
//
// Every response, including refusals and errors, carries
// X-Content-Type-Options: nosniff, Referrer-Policy: same-origin,
// Strict-Transport-Security, and a Content-Security-Policy that allows only
// Shadetree's own stylesheets and images, submits forms only to Shadetree,
// and forbids framing. Nothing but the stylesheets and the logo may be
// cached, and the logo only once the browser checks that it is unchanged.
// Cross-origin unsafe requests are refused with 403 by
// [http.CrossOriginProtection], before any route, so no other site can sign
// a browser in or out or change the settings, and request bodies are capped
// at 1 MiB.
//
// # Logging and errors
//
// The handler logs one "http request" event at Info level per request, with
// its method, path without the query string, status, and duration_ms; refused
// requests are logged too, and a response with no explicit status or body is
// logged as the 200 that net/http sends. A successful GET /healthz is logged
// at Debug level instead, so a health check every few seconds does not crowd
// the log. Each page's Store calls share a
// deadline of 10 seconds, well inside serve's 30-second write timeout, so a
// stalled database ends in a 500 page the browser still receives. A Store
// error, including that deadline passing, is logged at Error level as "page
// failed", with the path and the error, and shown to the browser only as a
// generic 500 page. A template failure is logged at Error level as "render
// failed" and answered with a plain 500 before any of the page is written. A
// failure to write a rendered page, usually a client that went away, is
// logged only at Debug level as "write response failed".
package web

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/reading"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/workrecord"
)

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

// pageTimeout bounds the Store work of one page request. net/http's
// WriteTimeout does not cancel a request's context, so without it a stalled
// database would hold the handler after the connection's write deadline has
// passed, and the browser would get no response. It is well under serve's
// 30-second WriteTimeout so the error page can still be written.
const pageTimeout = 10 * time.Second

// maxRequestBody bounds request bodies in bytes, far above any form's.
const maxRequestBody = 1 << 20

// contentSecurityPolicy allows only Shadetree's own stylesheets, images,
// and framed files, and forms that submit to Shadetree.
const contentSecurityPolicy = "default-src 'none'; style-src 'self'; img-src 'self'; frame-src 'self'; " +
	"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// Store is what the pages read and write; [store.Store] implements it. The
// handler passes every call a context derived from the request's, which
// carries its cancellation and adds a 10-second deadline shared by all of one
// page's calls; a Store should return promptly once that context is done. The
// handler is safe for concurrent requests when the Store is safe for
// concurrent use. The fleet page calls Fills once per vehicle.
//
// Vehicles returns the vehicles to list, in display order, and should leave
// out deleted ones. Vehicle returns one vehicle, or an error matching
// [store.ErrNotFound] under [errors.Is] for a missing or deleted vehicle,
// which the handler shows as a 404 page. Fills returns a vehicle's fills that
// are not deleted, in nondecreasing odometer order, as the fuel package's
// economy calculation requires; a vehicle without fills returns no fills and
// no error. The other record methods behave as [store.Store]'s do: a list
// leaves out deleted records, and a single record that is missing or
// deleted is [store.ErrNotFound]. Attachments with an empty owner type
// lists every attachment. Any other error becomes a 500 page. Ping returns
// nil when the database answers; GET /healthz calls it with a 2-second
// deadline.
//
// Settings returns the site's settings, which every request but the
// stylesheets' and the health check's reads once, with a deadline of its
// own: when it fails, the request goes on with every setting at its
// default. SaveSettings applies the settings page's change to the
// settings as stored, recording the acting user's ID, so a save never
// undoes another's change to a setting its own form left alone, and
// returns a *[github.com/nugget/shadetree/internal/check.Error] for
// invalid input.
type Store interface {
	Ping(ctx context.Context) error
	Vehicles(ctx context.Context) ([]vehicle.Vehicle, error)
	Vehicle(ctx context.Context, id int64) (vehicle.Vehicle, error)
	Fills(ctx context.Context, vehicleID int64) ([]fuel.Fill, error)
	WorkRecords(ctx context.Context, vehicleID int64) ([]workrecord.WorkRecord, error)
	WorkRecord(ctx context.Context, id int64) (workrecord.WorkRecord, error)
	Registrations(ctx context.Context, vehicleID int64) ([]registration.Registration, error)
	Registration(ctx context.Context, id int64) (registration.Registration, error)
	Attachments(ctx context.Context, ownerType attachment.OwnerType, ownerID int64) ([]attachment.Attachment, error)
	Attachment(ctx context.Context, id int64) (attachment.Attachment, error)
	Readings(ctx context.Context, d files.Digest) ([]reading.Reading, error)
	Settings(ctx context.Context) (site.Settings, error)
	SaveSettings(ctx context.Context, actor int64, change func(*site.Fields)) (site.Settings, error)
}

// Options configures the pages.
type Options struct {
	// Location is the garage timezone, in which fill dates are shown. New
	// returns an error when it is nil.
	Location *time.Location
	// Files is the file store whose files attachment pages show, and which
	// keeps the logo, or nil when the server keeps none, and so shows no
	// logo and takes none.
	Files *files.Store
}

// app holds what the handlers share. It is not modified after New returns,
// so concurrent requests need no locking. pages holds one template set per
// page, keyed by page name: each is parsed with its own copy of the layout
// because every page defines the same "content" template. pageTimeout is a
// field rather than the constant so tests can shorten it.
type app struct {
	store       Store
	accounts    Accounts
	opts        Options
	pages       map[string]*template.Template
	logger      *slog.Logger
	pageTimeout time.Duration
	signIns     signInLimits
}

// New returns the handler for every route described in the package
// documentation. It returns an error, and no handler, when s, accounts, or
// logger is nil or opts.Location is nil; a non-nil interface holding a nil
// pointer is not detected. It parses the embedded templates once; a parse error names the
// page and means the templates are malformed, a defect in the build rather
// than in configuration. No error is a sentinel. New does not call s; the
// handler calls it on each page request.
func New(s Store, accounts Accounts, opts Options, logger *slog.Logger) (http.Handler, error) {
	return newHandler(s, accounts, opts, logger, pageTimeout)
}

// newHandler is [New] with the per-page Store deadline as a parameter, so
// tests can exercise it without waiting for [pageTimeout].
func newHandler(s Store, accounts Accounts, opts Options, logger *slog.Logger, timeout time.Duration) (http.Handler, error) {
	switch {
	case s == nil:
		return nil, errors.New("nil Store")
	case accounts == nil:
		return nil, errors.New("nil Accounts")
	case logger == nil:
		return nil, errors.New("nil logger")
	case opts.Location == nil:
		return nil, errors.New("nil Options.Location")
	}
	a := &app{store: s, accounts: accounts, opts: opts, pages: map[string]*template.Template{}, logger: logger,
		pageTimeout: timeout, signIns: newSignInLimits(time.Now)}
	for _, page := range []string{"fleet", "vehicle", "workrecord", "registration", "attachment", "error", "signin",
		"password", "settings"} {
		parsed, err := template.ParseFS(templateFiles, "templates/layout.html", "templates/parts.html",
			"templates/"+page+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s page templates: %w", page, err)
		}
		a.pages[page] = parsed
	}
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return nil, fmt.Errorf("open embedded static files: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", a.fleet)
	mux.HandleFunc("GET /vehicles/{id}", a.vehicle)
	mux.HandleFunc("GET /work-records/{id}", a.workRecord)
	mux.HandleFunc("GET /registrations/{id}", a.registration)
	mux.HandleFunc("GET /attachments/{id}", a.attachment)
	mux.HandleFunc("GET /files/{sha256}", a.file)
	mux.HandleFunc("GET /settings", a.settingsForm)
	mux.HandleFunc("POST /settings", a.saveSettings)
	mux.HandleFunc("GET /logo", a.logo)
	// {file} matches one nonempty segment, so GET /static/ itself is a 404
	// rather than the file server's directory listing.
	mux.Handle("GET /static/{file}", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("GET /signin", a.signInForm)
	mux.HandleFunc("POST /signin", a.signIn)
	mux.HandleFunc("POST /signout", a.signOut)
	mux.HandleFunc("GET /password", a.passwordForm)
	mux.HandleFunc("POST /password", a.setPassword)

	handler := a.requireSession(mux)
	handler = a.loadSettings(handler)
	handler = http.NewCrossOriginProtection().Handler(handler)
	handler = http.MaxBytesHandler(handler, maxRequestBody)
	handler = securityHeaders(handler)
	return logRequests(handler, logger), nil
}

func (a *app) fleet(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	page, err := a.fleetPage(ctx, a.frame(r, "Fleet"))
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "fleet", page)
}

// healthTimeout bounds the database check behind GET /healthz, inside the
// health command's own deadline so the check always gets an answer.
const healthTimeout = 2 * time.Second

// health answers GET /healthz with whether the database answers, and nothing
// more, so the route can be public once Shadetree is reachable.
func (a *app) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
	defer cancel()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	status, body := http.StatusOK, "ok\n"
	if err := a.store.Ping(ctx); err != nil {
		a.logger.WarnContext(r.Context(), "health check failed", "error", err)
		status, body = http.StatusServiceUnavailable, "unavailable\n"
	}
	w.WriteHeader(status)
	if _, err := io.WriteString(w, body); err != nil {
		a.logger.DebugContext(r.Context(), "write response failed", "page", "health", "error", err)
	}
}

func (a *app) vehicle(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	v, ok := lookup(ctx, a, w, r, "vehicle", a.store.Vehicle)
	if !ok {
		return
	}
	// ErrNotFound from here on is not a missing vehicle, so it is a 500.
	page, err := a.vehiclePage(ctx, a.frame(r, v.Name), v)
	if err == nil {
		err = a.recordSections(ctx, &page, v)
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "vehicle", page)
}

// frame is what the layout shows around every page: the site's name and
// logo, the page's title, and who is signed in. Each page's data embeds it.
type frame struct {
	SiteName, Title string
	// Logo is whether the header shows the site's logo.
	Logo bool
	// User names the signed-in person, and is empty on the pages that need
	// no session. Admin is whether they may change the site's settings.
	User  string
	Admin bool
}

// frame returns the frame for a page titled title, with the settings that
// r's context holds and the person its session authenticates.
func (a *app) frame(r *http.Request, title string) frame {
	settings := settingsFrom(r.Context())
	f := frame{SiteName: cmp.Or(settings.SiteName, site.DefaultName), Title: title,
		Logo: settings.LogoSHA256 != nil && a.opts.Files != nil}
	if p, ok := account.FromContext(r.Context()); ok {
		f.User, f.Admin = cmp.Or(p.DisplayName, p.Username), p.Admin
	}
	return f
}

// errorPage is the data for the error template. Its message is fixed text
// chosen by the handler, never an error's text, which may describe the
// database.
type errorPage struct {
	frame
	Message string
}

// notFound answers a 404 page saying there is no such thing as what names.
func (a *app) notFound(w http.ResponseWriter, r *http.Request, what string) {
	a.render(w, r, http.StatusNotFound, "error", errorPage{frame: a.frame(r, "Not found"),
		Message: "There is no such " + what + "."})
}

func (a *app) serverError(w http.ResponseWriter, r *http.Request, err error) {
	a.logger.ErrorContext(r.Context(), "page failed", "path", r.URL.Path, "error", err)
	a.render(w, r, http.StatusInternalServerError, "error", errorPage{frame: a.frame(r, "Something went wrong"),
		Message: "The page could not be shown."})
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

// securityHeaders sets its headers before calling next, so they apply to
// every response, including the refusals and errors of inner handlers.
// Everything but the stylesheets is marked never to be cached, since pages
// show a signed-in person's records.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			header.Set("Cache-Control", "no-store")
		}
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "same-origin")
		header.Set("Strict-Transport-Security", "max-age=31536000")
		next.ServeHTTP(w, r)
	})
}

// statusRecorder remembers the status a handler wrote, for the request log.
// A Write without a WriteHeader records 200, as net/http sends. A handler
// that writes nothing at all leaves the status 0, which [logRequests] logs as
// the 200 net/http sends then. Unwrap lets [http.ResponseController] reach
// the underlying writer.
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
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		level := slog.LevelInfo
		if r.URL.Path == "/healthz" && status == http.StatusOK {
			level = slog.LevelDebug
		}
		logger.Log(r.Context(), level, "http request", "method", r.Method, "path", r.URL.Path,
			"status", status, "duration_ms", time.Since(start).Milliseconds())
	})
}
