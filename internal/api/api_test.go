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
	return account.Principal{UserID: 7, Username: "alice", DisplayName: "Alice", TokenPublicID: "0123456789abcdef", TokenName: "laptop",
		TokenCreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), TokenExpiresAt: time.Date(2026, 4, 2, 3, 4, 5, 0, time.UTC)}, nil
}

// stubStore answers with its vehicles and records, or fails every call with
// err. A method that finds no vehicle or record with the requested ID
// returns store.ErrNotFound, and a create returns the first one.
type stubStore struct {
	vehicles []store.Vehicle
	records  []store.WorkRecord
	err      error
	// calls, when not nil, collects the calls the handler made, except to
	// Vehicles.
	calls *[]storeCall
}

// storeCall is one method call that stubStore saw.
type storeCall struct {
	Method string
	Actor  int64
	// ID is the vehicle's or record's ID, and the vehicle's for WorkRecords.
	ID      int64
	Input   store.WorkRecordInput
	Vehicle store.VehicleInput
}

func (s stubStore) Vehicles(context.Context) ([]store.Vehicle, error) { return s.vehicles, s.err }

func (s stubStore) Vehicle(_ context.Context, id int64) (store.Vehicle, error) {
	s.note(storeCall{Method: "Vehicle", ID: id})
	return s.findVehicle(id)
}

func (s stubStore) CreateVehicle(_ context.Context, actor int64, in store.VehicleInput) (store.Vehicle, error) {
	s.note(storeCall{Method: "CreateVehicle", Actor: actor, Vehicle: in})
	if s.err != nil || len(s.vehicles) == 0 {
		return store.Vehicle{}, cmp.Or(s.err, errors.New("stubStore has no vehicle to return"))
	}
	return s.vehicles[0], nil
}

func (s stubStore) ReplaceVehicle(_ context.Context, actor, id int64, in store.VehicleInput) (store.Vehicle, error) {
	s.note(storeCall{Method: "ReplaceVehicle", Actor: actor, ID: id, Vehicle: in})
	return s.findVehicle(id)
}

func (s stubStore) DeleteVehicle(_ context.Context, actor, id int64) error {
	s.note(storeCall{Method: "DeleteVehicle", Actor: actor, ID: id})
	_, err := s.findVehicle(id)
	return err
}

func (s stubStore) findVehicle(id int64) (store.Vehicle, error) {
	if s.err != nil {
		return store.Vehicle{}, s.err
	}
	for _, v := range s.vehicles {
		if v.ID == id {
			return v, nil
		}
	}
	return store.Vehicle{}, store.ErrNotFound
}

func (s stubStore) WorkRecords(_ context.Context, vehicleID int64) ([]store.WorkRecord, error) {
	s.note(storeCall{Method: "WorkRecords", ID: vehicleID})
	return s.records, s.err
}

func (s stubStore) WorkRecord(_ context.Context, id int64) (store.WorkRecord, error) {
	s.note(storeCall{Method: "WorkRecord", ID: id})
	return s.find(id)
}

func (s stubStore) CreateWorkRecord(_ context.Context, actor int64, in store.WorkRecordInput) (store.WorkRecord, error) {
	s.note(storeCall{Method: "CreateWorkRecord", Actor: actor, Input: in})
	if s.err != nil || len(s.records) == 0 {
		return store.WorkRecord{}, cmp.Or(s.err, errors.New("stubStore has no record to return"))
	}
	return s.records[0], nil
}

func (s stubStore) ReplaceWorkRecord(_ context.Context, actor, id int64, in store.WorkRecordInput) (store.WorkRecord, error) {
	s.note(storeCall{Method: "ReplaceWorkRecord", Actor: actor, ID: id, Input: in})
	return s.find(id)
}

func (s stubStore) DeleteWorkRecord(_ context.Context, actor, id int64) error {
	s.note(storeCall{Method: "DeleteWorkRecord", Actor: actor, ID: id})
	_, err := s.find(id)
	return err
}

func (s stubStore) find(id int64) (store.WorkRecord, error) {
	if s.err != nil {
		return store.WorkRecord{}, s.err
	}
	for _, r := range s.records {
		if r.ID == id {
			return r, nil
		}
	}
	return store.WorkRecord{}, store.ErrNotFound
}

func (s stubStore) note(c storeCall) {
	if s.calls != nil {
		*s.calls = append(*s.calls, c)
	}
}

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
// authentication fails here. GET routes are also sent as HEAD, and a {id}
// wildcard is sent as 1.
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
