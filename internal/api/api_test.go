package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/buildinfo"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/reading"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/workrecord"
)

// goodToken is the one token stubAuth accepts. It is synthetic.
const goodToken = "shadetree_0123456789abcdef_" + "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

// testOptions is the synthetic server that call gives every handler. Its
// start time is outside UTC and has a fraction of a second, which the
// version route must convert and drop.
var testOptions = Options{
	Build: buildinfo.Info{Version: "v1.2.3", Revision: "0123456789abcdef0123456789abcdef01234567", Branch: "main",
		BuildDate: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), BuildUser: "builder@example", GoVersion: "go1.27.4",
		Platform: "linux/amd64"},
	StartedAt: time.Date(2026, 1, 2, 3, 4, 5, 999, time.FixedZone("UTC-6", -6*60*60)),
}

// stubAuth accepts goodToken, refuses others, or fails with err.
type stubAuth struct {
	err error
	// deadline, when not nil, receives the deadline Authenticate was called
	// with, or the zero time if it had none.
	deadline *time.Time
}

func (s stubAuth) Authenticate(ctx context.Context, token string) (account.Principal, error) {
	if s.deadline != nil {
		*s.deadline, _ = ctx.Deadline()
	}
	if s.err != nil {
		return account.Principal{}, s.err
	}
	if token != goodToken {
		return account.Principal{}, fmt.Errorf("%w: wrong secret for token 0123456789abcdef", account.ErrInvalidToken)
	}
	return account.Principal{UserID: 7, Username: "alice", DisplayName: "Alice", TokenPublicID: "0123456789abcdef", TokenName: "laptop",
		TokenCreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), TokenExpiresAt: time.Date(2026, 4, 2, 3, 4, 5, 0, time.UTC)}, nil
}

// stubStore answers Vehicles with its vehicles, and the other methods with
// store.ErrNotFound, or fails every call with err. The resource packages
// test their own routes; these tests need only the server around them.
type stubStore struct {
	vehicles []vehicle.Vehicle
	err      error
	// deadline, when not nil, receives the deadline Vehicles was called
	// with, or the zero time if it had none.
	deadline *time.Time
}

func (s stubStore) Vehicles(ctx context.Context) ([]vehicle.Vehicle, error) {
	if s.deadline != nil {
		*s.deadline, _ = ctx.Deadline()
	}
	return s.vehicles, s.err
}

func (s stubStore) fail() error { return cmp.Or(s.err, store.ErrNotFound) }

func (s stubStore) Vehicle(context.Context, int64) (vehicle.Vehicle, error) {
	return vehicle.Vehicle{}, s.fail()
}

func (s stubStore) CreateVehicle(context.Context, int64, vehicle.Fields) (vehicle.Vehicle, error) {
	return vehicle.Vehicle{}, s.fail()
}

func (s stubStore) ReplaceVehicle(context.Context, int64, int64, vehicle.Fields) (vehicle.Vehicle, error) {
	return vehicle.Vehicle{}, s.fail()
}

func (s stubStore) DeleteVehicle(context.Context, int64, int64) error { return s.fail() }

func (s stubStore) WorkRecords(context.Context, int64) ([]workrecord.WorkRecord, error) {
	return nil, s.err
}

func (s stubStore) WorkRecord(context.Context, int64) (workrecord.WorkRecord, error) {
	return workrecord.WorkRecord{}, s.fail()
}

func (s stubStore) CreateWorkRecord(context.Context, int64, workrecord.Fields) (workrecord.WorkRecord, error) {
	return workrecord.WorkRecord{}, s.fail()
}

func (s stubStore) ReplaceWorkRecord(context.Context, int64, int64, workrecord.Fields) (workrecord.WorkRecord, error) {
	return workrecord.WorkRecord{}, s.fail()
}

func (s stubStore) DeleteWorkRecord(context.Context, int64, int64) error { return s.fail() }

func (s stubStore) Registrations(context.Context, int64) ([]registration.Registration, error) {
	return nil, s.err
}

func (s stubStore) Registration(context.Context, int64) (registration.Registration, error) {
	return registration.Registration{}, s.fail()
}

func (s stubStore) CreateRegistration(context.Context, int64, registration.Fields) (registration.Registration, error) {
	return registration.Registration{}, s.fail()
}

func (s stubStore) ReplaceRegistration(context.Context, int64, int64, registration.Fields) (registration.Registration, error) {
	return registration.Registration{}, s.fail()
}

func (s stubStore) DeleteRegistration(context.Context, int64, int64) error { return s.fail() }

func (s stubStore) Readings(context.Context, files.Digest) ([]reading.Reading, error) {
	return nil, s.err
}

func (s stubStore) CreateReading(context.Context, int64, files.Digest, reading.Fields) (reading.Reading, error) {
	return reading.Reading{}, s.fail()
}

func (s stubStore) Attachments(context.Context, attachment.OwnerType, int64) ([]attachment.Attachment, error) {
	return nil, s.err
}

func (s stubStore) Attachment(context.Context, int64) (attachment.Attachment, error) {
	return attachment.Attachment{}, s.fail()
}

func (s stubStore) CreateAttachment(context.Context, int64, attachment.Fields, attachment.File) (attachment.Attachment, error) {
	return attachment.Attachment{}, s.fail()
}

func (s stubStore) ReplaceAttachment(context.Context, int64, int64, attachment.Fields, attachment.File) (
	attachment.Attachment, error) {
	return attachment.Attachment{}, s.fail()
}

func (s stubStore) DeleteAttachment(context.Context, int64, int64) error { return s.fail() }

// call sends one request without a body through a fresh handler and
// returns the response and the log it wrote.
func call(t *testing.T, auth Authenticator, s Store, method, path string, headers ...string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	return callWithBody(t, auth, s, method, path, "", headers...)
}

// callWithBody is call with a request body.
func callWithBody(t *testing.T, auth Authenticator, s Store, method, path, body string, headers ...string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var log bytes.Buffer
	h, err := New(auth, s, testOptions, slog.New(slog.NewJSONHandler(&log, nil)))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w, log.String()
}

func TestAuthentication(t *testing.T) {
	t.Parallel()
	year := 1999
	ok := stubStore{vehicles: []vehicle.Vehicle{{ID: 1, Fields: vehicle.Fields{Name: "Example Roadster", ModelYear: &year,
		Make: "Example", Model: "Roadster", DistanceUnit: "mi", VolumeUnit: "us_gal", Details: json.RawMessage("{}")}}}}
	tests := []struct {
		name       string
		auth       Authenticator
		store      Store
		method     string
		path       string
		headers    []string
		wantStatus int
		wantBody   string
	}{
		{name: "no header", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/whoami",
			wantStatus: http.StatusUnauthorized, wantBody: `{"error":"unauthorized"}`},
		{name: "wrong scheme", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/whoami",
			headers: []string{"Authorization", "Basic " + goodToken}, wantStatus: http.StatusUnauthorized},
		{name: "two headers", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/whoami",
			headers: []string{"Authorization", "Bearer " + goodToken, "Authorization", "Bearer " + goodToken}, wantStatus: http.StatusUnauthorized},
		{name: "extra space", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/whoami",
			headers: []string{"Authorization", "Bearer  " + goodToken}, wantStatus: http.StatusUnauthorized},
		{name: "refused token", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/whoami",
			headers: []string{"Authorization", "Bearer shadetree_nope"}, wantStatus: http.StatusUnauthorized},
		{name: "unknown path without a token", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/secrets",
			wantStatus: http.StatusUnauthorized},
		{name: "authenticator unavailable", auth: stubAuth{err: fmt.Errorf("look up token: %w", context.DeadlineExceeded)}, store: ok,
			method: http.MethodGet, path: "/api/v1/whoami", headers: []string{"Authorization", "Bearer " + goodToken},
			wantStatus: http.StatusServiceUnavailable, wantBody: `{"error":"unavailable"}`},
		{name: "authenticator faults", auth: stubAuth{err: errors.New("look up token: permission denied")}, store: ok,
			method: http.MethodGet, path: "/api/v1/whoami", headers: []string{"Authorization", "Bearer " + goodToken},
			wantStatus: http.StatusInternalServerError, wantBody: `{"error":"internal_error"}`},
		{name: "whoami", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/whoami",
			headers:    []string{"Authorization", "bearer " + goodToken},
			wantStatus: http.StatusOK,
			wantBody: `{"user":{"username":"alice","display_name":"Alice","admin":false},` +
				`"token":{"id":"0123456789abcdef","name":"laptop","created_at":"2026-01-02T03:04:05Z","expires_at":"2026-04-02T03:04:05Z"}}`},
		{name: "vehicles", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/vehicles",
			headers:    []string{"Authorization", "Bearer " + goodToken},
			wantStatus: http.StatusOK,
			wantBody: `{"vehicles":[{"id":1,"name":"Example Roadster","model_year":1999,"make":"Example",` +
				`"model":"Roadster","vin":"","plate":"","distance_unit":"mi","volume_unit":"us_gal",` +
				`"in_service_on":null,"acquired_on":null,"acquired_odometer":null,"retired_on":null,"details":{},` +
				`"notes":"","import_source":null,"created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}]}`},
		{name: "version", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/version",
			headers:    []string{"Authorization", "Bearer " + goodToken},
			wantStatus: http.StatusOK,
			wantBody: `{"version":"v1.2.3","revision":"0123456789abcdef0123456789abcdef01234567","branch":"main",` +
				`"modified":false,"build_date":"2026-01-02T03:04:05Z","build_user":"builder@example",` +
				`"go_version":"go1.27.4","platform":"linux/amd64","started_at":"2026-01-02T09:04:05Z"}`},
		{name: "no vehicles", auth: stubAuth{}, store: stubStore{}, method: http.MethodGet, path: "/api/v1/vehicles",
			headers: []string{"Authorization", "Bearer " + goodToken}, wantStatus: http.StatusOK, wantBody: `{"vehicles":[]}`},
		{name: "store faults", auth: stubAuth{}, store: stubStore{err: errors.New("scan vehicle: unexpected type")},
			method: http.MethodGet, path: "/api/v1/vehicles", headers: []string{"Authorization", "Bearer " + goodToken},
			wantStatus: http.StatusInternalServerError, wantBody: `{"error":"internal_error"}`},
		{name: "store unavailable", auth: stubAuth{}, store: stubStore{err: fmt.Errorf("list vehicles: %w", context.DeadlineExceeded)},
			method: http.MethodGet, path: "/api/v1/vehicles", headers: []string{"Authorization", "Bearer " + goodToken},
			wantStatus: http.StatusServiceUnavailable, wantBody: `{"error":"unavailable"}`},
		{name: "unknown path with a token", auth: stubAuth{}, store: ok, method: http.MethodGet, path: "/api/v1/secrets",
			headers: []string{"Authorization", "Bearer " + goodToken}, wantStatus: http.StatusNotFound},
		{name: "wrong method", auth: stubAuth{}, store: ok, method: http.MethodPost, path: "/api/v1/whoami",
			headers: []string{"Authorization", "Bearer " + goodToken}, wantStatus: http.StatusMethodNotAllowed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			w, log := call(t, test.auth, test.store, test.method, test.path, test.headers...)
			if w.Code != test.wantStatus {
				t.Fatalf("%s %s = %d, want %d; body %q", test.method, test.path, w.Code, test.wantStatus, w.Body.String())
			}
			if test.wantBody != "" && strings.TrimSpace(w.Body.String()) != test.wantBody {
				t.Errorf("body = %s\nwant %s", strings.TrimSpace(w.Body.String()), test.wantBody)
			}
			if test.wantStatus == http.StatusUnauthorized && w.Header().Get("WWW-Authenticate") != `Bearer realm="shadetree"` {
				t.Errorf("WWW-Authenticate = %q, want the Bearer challenge", w.Header().Get("WWW-Authenticate"))
			}
			for header, want := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff"} {
				if got := w.Header().Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
			// The log must never hold a token's secret or the header.
			if strings.Contains(log, "00112233445566778899") || strings.Contains(log, "Authorization") {
				t.Errorf("log holds a secret or the Authorization header:\n%s", log)
			}
		})
	}
}

// TestEveryRouteRequiresAToken sends each route that New registers, without
// a token, and expects the uniform refusal, so a route that skips
// authentication fails here. GET routes are also sent as HEAD, a {id}
// wildcard is sent as 1, and a {sha256} wildcard as a synthetic digest.
func TestEveryRouteRequiresAToken(t *testing.T) {
	t.Parallel()
	routes := (&handler{}).routes()
	if len(routes) == 0 {
		t.Fatal("routes() is empty")
	}
	for pattern := range routes {
		routeMethod, path, ok := strings.Cut(pattern, " ")
		if !ok {
			t.Fatalf("route %q has no method", pattern)
		}
		path = strings.ReplaceAll(path, "{id}", "1")
		path = strings.ReplaceAll(path, "{sha256}", strings.Repeat("ab", 32))
		if strings.ContainsAny(path, "{}") {
			t.Fatalf("route %q has a wildcard this test cannot fill", pattern)
		}
		methods := []string{routeMethod}
		if routeMethod == http.MethodGet {
			methods = append(methods, http.MethodHead)
		}
		for _, method := range methods {
			w, _ := call(t, stubAuth{}, stubStore{}, method, path)
			if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") != `Bearer realm="shadetree"` {
				t.Errorf("%s %s without a token = %d with WWW-Authenticate %q, want 401 with the Bearer challenge",
					method, path, w.Code, w.Header().Get("WWW-Authenticate"))
			}
			if body := strings.TrimSpace(w.Body.String()); method != http.MethodHead && body != `{"error":"unauthorized"}` {
				t.Errorf("%s %s without a token body = %s, want the uniform refusal", method, path, body)
			}
		}
	}
}

// TestRequestLog checks the "api request" event for an authenticated
// request: it names the user and token, never the secret.
func TestRequestLog(t *testing.T) {
	t.Parallel()
	_, log := call(t, stubAuth{}, stubStore{}, http.MethodGet, "/api/v1/whoami", "Authorization", "Bearer "+goodToken)
	var event struct {
		Msg    string `json:"msg"`
		Status int    `json:"status"`
		User   string `json:"user"`
		Token  string `json:"token"`
	}
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &event); err != nil {
		t.Fatalf("parse log %q: %v", log, err)
	}
	if event.Msg != "api request" || event.Status != http.StatusOK || event.User != "alice" || event.Token != "0123456789abcdef" {
		t.Fatalf("log event = %+v, want an api request by alice with token 0123456789abcdef", event)
	}
}

func TestNewRejectsMissingInputs(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	tests := []struct {
		name   string
		auth   Authenticator
		store  Store
		logger *slog.Logger
	}{
		{name: "nil Authenticator", store: stubStore{}, logger: logger},
		{name: "nil Store", auth: stubAuth{}, logger: logger},
		{name: "nil logger", auth: stubAuth{}, store: stubStore{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if _, err := New(test.auth, test.store, Options{}, test.logger); err == nil {
				t.Fatalf("New() with a %s succeeded, want an error", test.name)
			}
		})
	}
}

// TestBodyLimit checks that the server caps a body before any route reads
// it, and that the route then answers too_large.
func TestBodyLimit(t *testing.T) {
	t.Parallel()
	body := `{"notes": "` + strings.Repeat("x", maxRequestBody) + `"}`
	w, _ := callWithBody(t, stubAuth{}, stubStore{}, http.MethodPost, "/api/v1/work-records", body,
		"Authorization", "Bearer "+goodToken, "Content-Type", "application/json")
	if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusRequestEntityTooLarge || got != `{"error":"too_large"}` {
		t.Fatalf("POST of %d bytes = %d %s, want 413 too_large", len(body), w.Code, got)
	}
}

// TestUploadBodyLimit checks that the upload route, alone, takes a body
// past maxRequestBody, since its body is a whole file.
func TestUploadBodyLimit(t *testing.T) {
	t.Parallel()
	fileStore, err := files.Open(t.TempDir())
	if err != nil {
		t.Fatalf("files.Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := fileStore.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	h, err := New(stubAuth{}, stubStore{}, Options{Files: fileStore}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	// A PNG's signature is all it takes to sniff as one.
	body := "\x89PNG\r\n\x1a\n" + strings.Repeat("x", maxRequestBody)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/files", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+goodToken)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/files of %d bytes = %d %s, want 201", len(body), w.Code, w.Body.String())
	}
}

// TestRequestDeadline checks that authentication and the route share one
// deadline, so a request's database work has one budget, which nothing
// resets between the two.
func TestRequestDeadline(t *testing.T) {
	t.Parallel()
	var authDeadline, storeDeadline time.Time
	w, _ := call(t, stubAuth{deadline: &authDeadline}, stubStore{deadline: &storeDeadline}, http.MethodGet,
		"/api/v1/vehicles", "Authorization", "Bearer "+goodToken)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/vehicles = %d, want 200", w.Code)
	}
	if left := time.Until(authDeadline); authDeadline.IsZero() || left <= 0 || left > requestTimeout {
		t.Fatalf("Authenticate ran with deadline %v, %v from now; want one within %v", authDeadline, left, requestTimeout)
	}
	if !storeDeadline.Equal(authDeadline) {
		t.Fatalf("Vehicles ran with deadline %v, want Authenticate's %v", storeDeadline, authDeadline)
	}
}

// TestBodiesStayOutOfTheLog sends a body the store refuses, and checks that
// none of it reaches the log.
func TestBodiesStayOutOfTheLog(t *testing.T) {
	t.Parallel()
	refused := &check.Error{Field: "vin", Problem: "another vehicle has it"}
	w, log := callWithBody(t, stubAuth{}, stubStore{err: refused}, http.MethodPost, "/api/v1/vehicles",
		`{"name": "Example Coupe", "vin": "EXAMPLEVIN0000001", "plate": "EXM123"}`,
		"Authorization", "Bearer "+goodToken, "Content-Type", "application/json")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/v1/vehicles = %d, want 400", w.Code)
	}
	for _, secret := range []string{"Example Coupe", "EXAMPLEVIN0000001", "EXM123", goodToken} {
		if strings.Contains(log, secret) {
			t.Errorf("log holds %q:\n%s", secret, log)
		}
	}
}
