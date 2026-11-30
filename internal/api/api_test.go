package api

import (
	"bytes"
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
	"github.com/nugget/shadetree/internal/buildinfo"
	"github.com/nugget/shadetree/internal/store"
)

// goodToken is the one token stubAuth accepts. It is synthetic.
const goodToken = "shadetree_0123456789abcdef_" + "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

// testOptions is the synthetic server that call gives every handler. Its
// start time is outside UTC and has a fraction of a second, which the
// version route must convert and drop.
var testOptions = Options{
	Build: buildinfo.Info{Version: "v1.2.3", Revision: "0123456789abcdef0123456789abcdef01234567", Branch: "main",
		BuildDate: "2026-01-02T03:04:05Z", BuildUser: "builder@example", GoVersion: "go1.27.4", Platform: "linux/amd64"},
	StartedAt: time.Date(2026, 1, 2, 3, 4, 5, 999, time.FixedZone("UTC-6", -6*60*60)),
}

// stubAuth accepts goodToken, refuses others, or fails with err.
type stubAuth struct{ err error }

func (s stubAuth) Authenticate(_ context.Context, token string) (account.Principal, error) {
	if s.err != nil {
		return account.Principal{}, s.err
	}
	if token != goodToken {
		return account.Principal{}, fmt.Errorf("%w: wrong secret for token 0123456789abcdef", account.ErrInvalidToken)
	}
	return account.Principal{Username: "alice", DisplayName: "Alice", TokenPublicID: "0123456789abcdef", TokenName: "laptop",
		TokenCreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), TokenExpiresAt: time.Date(2026, 4, 2, 3, 4, 5, 0, time.UTC)}, nil
}

type stubStore struct {
	vehicles []store.Vehicle
	err      error
}

func (s stubStore) Vehicles(context.Context) ([]store.Vehicle, error) { return s.vehicles, s.err }

// call sends one request through a fresh handler and returns the response
// and the log it wrote.
func call(t *testing.T, auth Authenticator, s Store, method, path string, headers ...string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var log bytes.Buffer
	h, err := New(auth, s, testOptions, slog.New(slog.NewJSONHandler(&log, nil)))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	r := httptest.NewRequestWithContext(t.Context(), method, path, nil)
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
	ok := stubStore{vehicles: []store.Vehicle{{ID: 1, Name: "Example Roadster", ModelYear: &year, Make: "Example",
		Model: "Roadster", DistanceUnit: "mi", VolumeUnit: "us_gal"}}}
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
				`"model":"Roadster","distance_unit":"mi","volume_unit":"us_gal"}]}`},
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

// TestEveryRouteRequiresAToken sends each route that New registers, with GET
// and HEAD and no token, and expects the uniform refusal, so a route that
// skips authentication fails here.
func TestEveryRouteRequiresAToken(t *testing.T) {
	t.Parallel()
	routes := (&handler{}).routes()
	if len(routes) == 0 {
		t.Fatal("routes() is empty")
	}
	for pattern := range routes {
		method, path, ok := strings.Cut(pattern, " ")
		if !ok || method != http.MethodGet {
			t.Fatalf("route %q is not a GET pattern; teach this test its methods", pattern)
		}
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			w, _ := call(t, stubAuth{}, stubStore{}, method, path)
			if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") != `Bearer realm="shadetree"` {
				t.Errorf("%s %s without a token = %d with WWW-Authenticate %q, want 401 with the Bearer challenge",
					method, path, w.Code, w.Header().Get("WWW-Authenticate"))
			}
			if body := strings.TrimSpace(w.Body.String()); method == http.MethodGet && body != `{"error":"unauthorized"}` {
				t.Errorf("GET %s without a token body = %s, want the uniform refusal", path, body)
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
