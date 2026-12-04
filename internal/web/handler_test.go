package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/reading"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/workrecord"
)

// stubStore is a synthetic [Store]. With block set, every call waits until
// its context is done and returns the context's error.
type stubStore struct {
	vehicles    []vehicle.Vehicle
	vehicleErr  error
	fillsErr    error
	pingErr     error
	settingsErr error
	block       bool
}

func (s stubStore) Ping(ctx context.Context) error {
	if err := s.wait(ctx); err != nil {
		return err
	}
	return s.pingErr
}

func (s stubStore) wait(ctx context.Context) error {
	if !s.block {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func (s stubStore) Vehicles(ctx context.Context) ([]vehicle.Vehicle, error) {
	if err := s.wait(ctx); err != nil {
		return nil, err
	}
	return s.vehicles, nil
}

func (s stubStore) Vehicle(ctx context.Context, id int64) (vehicle.Vehicle, error) {
	if err := s.wait(ctx); err != nil {
		return vehicle.Vehicle{}, err
	}
	if s.vehicleErr != nil {
		return vehicle.Vehicle{}, s.vehicleErr
	}
	return vehicle.Vehicle{ID: id, Fields: vehicle.Fields{Name: "Example Coupe", DistanceUnit: "mi", VolumeUnit: "us_gal"}}, nil
}

func (s stubStore) Fills(ctx context.Context, _ int64) ([]fuel.Fill, error) {
	if err := s.wait(ctx); err != nil {
		return nil, err
	}
	return nil, s.fillsErr
}

func (s stubStore) WorkRecords(ctx context.Context, _ int64) ([]workrecord.WorkRecord, error) {
	return nil, s.wait(ctx)
}

func (s stubStore) WorkRecord(ctx context.Context, _ int64) (workrecord.WorkRecord, error) {
	return workrecord.WorkRecord{}, cmp.Or(s.wait(ctx), store.ErrNotFound)
}

func (s stubStore) Registrations(ctx context.Context, _ int64) ([]registration.Registration, error) {
	return nil, s.wait(ctx)
}

func (s stubStore) Registration(ctx context.Context, _ int64) (registration.Registration, error) {
	return registration.Registration{}, cmp.Or(s.wait(ctx), store.ErrNotFound)
}

func (s stubStore) Attachments(ctx context.Context, _ attachment.OwnerType, _ int64) ([]attachment.Attachment, error) {
	return nil, s.wait(ctx)
}

func (s stubStore) Attachment(ctx context.Context, _ int64) (attachment.Attachment, error) {
	return attachment.Attachment{}, cmp.Or(s.wait(ctx), store.ErrNotFound)
}

func (s stubStore) Readings(ctx context.Context, _ files.Digest) ([]reading.Reading, error) {
	return nil, s.wait(ctx)
}

// Settings names the site Example Garage, or fails with settingsErr.
func (s stubStore) Settings(ctx context.Context) (site.Settings, error) {
	if err := cmp.Or(s.wait(ctx), s.settingsErr); err != nil {
		return site.Settings{}, err
	}
	return site.Settings{Fields: site.Fields{SiteName: "Example Garage"}}, nil
}

// SaveSettings saves nothing, since no test here saves settings.
func (s stubStore) SaveSettings(ctx context.Context, _ int64, _ func(*site.Fields)) (site.Settings, error) {
	return site.Settings{}, cmp.Or(s.wait(ctx), errors.New("stubStore saves no settings"))
}

func TestNewRejectsMissingInputs(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	opts := Options{Location: time.UTC}
	tests := []struct {
		name     string
		store    Store
		accounts Accounts
		opts     Options
		logger   *slog.Logger
		wantErr  string
	}{
		{name: "valid", store: stubStore{}, accounts: stubAccounts{}, opts: opts, logger: logger},
		{name: "nil store", accounts: stubAccounts{}, opts: opts, logger: logger, wantErr: "nil Store"},
		{name: "nil accounts", store: stubStore{}, opts: opts, logger: logger, wantErr: "nil Accounts"},
		{name: "nil logger", store: stubStore{}, accounts: stubAccounts{}, opts: opts, wantErr: "nil logger"},
		{name: "nil location", store: stubStore{}, accounts: stubAccounts{}, opts: Options{},
			logger: logger, wantErr: "nil Options.Location"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			handler, err := New(test.store, test.accounts, test.opts, test.logger)
			if test.wantErr == "" {
				if err != nil || handler == nil {
					t.Fatalf("New() = %v, %v; want a handler", handler, err)
				}
				return
			}
			if err == nil || err.Error() != test.wantErr || handler != nil {
				t.Fatalf("New() = %v, %v; want error %q", handler, err, test.wantErr)
			}
		})
	}
}

// serve sends a signed-in GET for path to a handler over s and returns the
// response code and body, failing the test if the handler does not return
// promptly.
func serve(t *testing.T, s Store, timeout time.Duration, path string) (int, string) {
	t.Helper()
	handler, err := newHandler(s, stubAccounts{}, Options{Location: time.UTC},
		slog.New(slog.DiscardHandler), timeout)
	if err != nil {
		t.Fatalf("newHandler() error = %v", err)
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	request.Header.Set("Cookie", sessionCookie+"="+goodSession)
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(recorder, request)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("GET %s did not return within 5s", path)
	}
	return recorder.Code, recorder.Body.String()
}

func TestPageStoreFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		store      stubStore
		path       string
		wantStatus int
		want       string
	}{
		{name: "fleet store stalls", store: stubStore{block: true}, path: "/",
			wantStatus: http.StatusInternalServerError, want: "Something went wrong"},
		{name: "vehicle store stalls", store: stubStore{block: true}, path: "/vehicles/1",
			wantStatus: http.StatusInternalServerError, want: "Something went wrong"},
		{name: "missing vehicle", store: stubStore{vehicleErr: store.ErrNotFound}, path: "/vehicles/1",
			wantStatus: http.StatusNotFound, want: "Not found"},
		{name: "fills not found is not a missing vehicle", store: stubStore{fillsErr: store.ErrNotFound},
			path: "/vehicles/1", wantStatus: http.StatusInternalServerError, want: "Something went wrong"},
		{name: "fills fail", store: stubStore{fillsErr: errors.New("synthetic failure")},
			path: "/vehicles/1", wantStatus: http.StatusInternalServerError, want: "Something went wrong"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			code, body := serve(t, test.store, 20*time.Millisecond, test.path)
			if code != test.wantStatus || !strings.Contains(body, test.want) {
				t.Fatalf("GET %s = %d, want %d with %q; body:\n%s", test.path, code, test.wantStatus, test.want, body)
			}
		})
	}
}

func TestFleetCount(t *testing.T) {
	t.Parallel()
	example := vehicle.Vehicle{ID: 1, Fields: vehicle.Fields{Name: "Example Coupe", DistanceUnit: "mi", VolumeUnit: "us_gal"}}
	tests := []struct {
		vehicles int
		want     string
	}{
		{0, `<p class="lede">0 vehicles</p>`},
		{1, `<p class="lede">1 vehicle</p>`},
		{2, `<p class="lede">2 vehicles</p>`},
	}
	for _, test := range tests {
		vehicles := make([]vehicle.Vehicle, test.vehicles)
		for i := range vehicles {
			vehicles[i] = example
		}
		code, body := serve(t, stubStore{vehicles: vehicles}, pageTimeout, "/")
		if code != http.StatusOK || !strings.Contains(body, test.want) {
			t.Errorf("%d vehicles: GET / = %d, want 200 with %q; body:\n%s", test.vehicles, code, test.want, body)
		}
	}
}

func TestLogRequestsStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    int
	}{
		{name: "writes nothing", handler: func(http.ResponseWriter, *http.Request) {}, want: http.StatusOK},
		{name: "writes a body", handler: func(w http.ResponseWriter, _ *http.Request) {
			if _, err := w.Write([]byte("ok")); err != nil {
				t.Errorf("write: %v", err)
			}
		}, want: http.StatusOK},
		{name: "writes a status", handler: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}, want: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var log bytes.Buffer
			handler := logRequests(test.handler, slog.New(slog.NewJSONHandler(&log, nil)))
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			handler.ServeHTTP(httptest.NewRecorder(), request)
			var event struct {
				Status int `json:"status"`
			}
			if err := json.Unmarshal(log.Bytes(), &event); err != nil {
				t.Fatalf("parse log %q: %v", log.String(), err)
			}
			if event.Status != test.want {
				t.Fatalf("logged status = %d, want %d", event.Status, test.want)
			}
		})
	}
}

// TestHealth checks GET /healthz's answer for a database that answers, one
// that fails, and one that stalls past the health deadline. The failure's
// cause must not reach the response.
func TestHealth(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		store      stubStore
		wantStatus int
		wantBody   string
	}{
		{name: "database answers", store: stubStore{}, wantStatus: http.StatusOK, wantBody: "ok\n"},
		{name: "database fails", store: stubStore{pingErr: errors.New("ping Shadetree database: refused by db.example.internal")},
			wantStatus: http.StatusServiceUnavailable, wantBody: "unavailable\n"},
		{name: "database stalls", store: stubStore{block: true},
			wantStatus: http.StatusServiceUnavailable, wantBody: "unavailable\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			code, body := serve(t, test.store, pageTimeout, "/healthz")
			if code != test.wantStatus || body != test.wantBody {
				t.Fatalf("GET /healthz = %d %q, want %d %q", code, body, test.wantStatus, test.wantBody)
			}
		})
	}
}

// TestHealthLogLevel checks that a passing health check stays out of the
// Info log, so frequent checks do not crowd it, while a failing one is logged.
func TestHealthLogLevel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		store   stubStore
		wantLog []string
	}{
		{name: "passing check", store: stubStore{}},
		{name: "failing check", store: stubStore{pingErr: errors.New("ping failed")},
			wantLog: []string{`"msg":"health check failed"`, `"msg":"http request"`, `"status":503`}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var log bytes.Buffer
			handler, err := newHandler(test.store, stubAccounts{}, Options{Location: time.UTC},
				slog.New(slog.NewJSONHandler(&log, nil)), pageTimeout)
			if err != nil {
				t.Fatalf("newHandler() error = %v", err)
			}
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
			request.Host = "127.0.0.1:8080"
			handler.ServeHTTP(httptest.NewRecorder(), request)
			if len(test.wantLog) == 0 && log.Len() != 0 {
				t.Fatalf("log = %q, want nothing at Info level", log.String())
			}
			for _, want := range test.wantLog {
				if !strings.Contains(log.String(), want) {
					t.Errorf("log = %q, want it to contain %s", log.String(), want)
				}
			}
		})
	}
}

// TestSettingsUnavailable checks that a page goes on with the default name
// when the settings can't be read, and that the settings page, which must
// never show or save those defaults, fails instead.
func TestSettingsUnavailable(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	handler, err := newHandler(stubStore{settingsErr: errors.New("synthetic outage")}, stubAccounts{admin: true},
		Options{Location: time.UTC}, slog.New(slog.NewJSONHandler(&log, nil)), pageTimeout)
	if err != nil {
		t.Fatalf("newHandler() error = %v", err)
	}
	for _, test := range []struct {
		path   string
		status int
		want   string
	}{
		{"/", http.StatusOK, "<title>Fleet · Shadetree</title>"},
		{"/settings", http.StatusInternalServerError, "The page could not be shown."},
		{"/logo", http.StatusNotFound, "There is no such logo."},
	} {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, test.path, nil)
		request.Header.Set("Cookie", sessionCookie+"="+goodSession)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != test.status || !strings.Contains(recorder.Body.String(), test.want) {
			t.Errorf("GET %s = %d %s, want %d with %q", test.path, recorder.Code, recorder.Body.String(), test.status,
				test.want)
		}
	}
	if !strings.Contains(log.String(), `"msg":"settings unavailable"`) {
		t.Errorf("log = %s, want settings unavailable", log.String())
	}
}
