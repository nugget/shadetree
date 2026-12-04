package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api"
	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/buildinfo"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/reading"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/web"
	"github.com/nugget/shadetree/internal/workrecord"
)

func TestServeRefusesHostNameAddress(t *testing.T) {
	t.Parallel()
	env := mapEnv(map[string]string{
		config.DatabaseURLEnv: "postgres://u@127.0.0.1:1/x", config.TimezoneEnv: "UTC", config.ListenEnv: "localhost:8080",
	})
	var output, diagnostics bytes.Buffer
	err := runme(t.Context(), &output, &diagnostics, []string{"serve"}, env)
	if err == nil || !strings.Contains(err.Error(), "literal IP address") {
		t.Fatalf("runme(serve) error = %v, want a refusal of the host name", err)
	}
}

// TestServeLogsBuildIdentity checks that serve's first event, once its
// configuration loads, names the build, before serve touches the database.
func TestServeLogsBuildIdentity(t *testing.T) {
	t.Parallel()
	env := mapEnv(map[string]string{
		config.DatabaseURLEnv: "postgres://u@127.0.0.1:1/x?connect_timeout=2", config.TimezoneEnv: "UTC",
	})
	var output, diagnostics bytes.Buffer
	if err := runme(t.Context(), &output, &diagnostics, []string{"serve"}, env); err == nil {
		t.Fatal("runme(serve) succeeded against an unreachable database")
	}
	first, _, _ := strings.Cut(diagnostics.String(), "\n")
	var event struct {
		Msg   string         `json:"msg"`
		Build buildinfo.Info `json:"build"`
	}
	if err := json.Unmarshal([]byte(first), &event); err != nil {
		t.Fatalf("parse the first event %q: %v", first, err)
	}
	if event.Msg != "starting" || event.Build != buildinfo.Read() {
		t.Fatalf("first event = %+v, want starting with the build %+v", event, buildinfo.Read())
	}
}

// TestServeReportsItsBuild runs serve against a migrated database and checks
// that GET /api/v1/version answers a valid token with this binary's build
// identity and serve's start time, in UTC to the second.
func TestServeReportsItsBuild(t *testing.T) {
	t.Parallel()
	url := migratedURL(t)
	if _, log, err := run(t, url, "user", "add", "alice"); err != nil {
		t.Fatalf("user add: %v\n%s", err, log)
	}
	out, log, err := run(t, url, "token", "create", "-name", "test", "alice")
	if err != nil {
		t.Fatalf("token create: %v\n%s", err, log)
	}
	// Each listener gets its own ephemeral loopback port. The first is the
	// loopback listener, which answers the API under /api/ too.
	addresses := make(chan string, 2)
	open := func(ctx context.Context, _ string) (net.Listener, error) {
		listener, err := listenTCP(ctx, "127.0.0.1:0")
		if err == nil {
			addresses <- listener.Addr().String()
		}
		return listener, err
	}
	env := mapEnv(map[string]string{config.DatabaseURLEnv: url, config.TimezoneEnv: "UTC"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	began := time.Now().UTC().Truncate(time.Second)
	done := make(chan error, 1)
	go func() {
		done <- serveWith(ctx, slog.New(slog.DiscardHandler), env, serveDeps{listen: open, clock: systemClock{}})
	}()
	var address string
	select {
	case address = <-addresses:
	case err := <-done:
		t.Fatalf("serve stopped before listening: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not start listening")
	}

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/api/v1/version", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(out))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("GET /api/v1/version: %v", err)
	}
	var body struct {
		buildinfo.Info
		StartedAt time.Time `json:"started_at"`
	}
	err = json.NewDecoder(response.Body).Decode(&body)
	if closeErr := response.Body.Close(); err != nil || closeErr != nil {
		t.Fatalf("read GET /api/v1/version: %v, %v", err, closeErr)
	}
	if response.StatusCode != http.StatusOK || body.Info != buildinfo.Read() {
		t.Fatalf("GET /api/v1/version = %d %+v, want 200 with the build %+v", response.StatusCode, body.Info, buildinfo.Read())
	}
	if body.StartedAt.Before(began) || body.StartedAt.After(time.Now()) || body.StartedAt.Location() != time.UTC ||
		body.StartedAt.Nanosecond() != 0 {
		t.Errorf("started_at = %v, want serve's start in UTC to the second, at or after %v", body.StartedAt, began)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve() error = %v, want nil after cancellation", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not return after cancellation")
	}
}

// TestRunServer serves a request, then checks that canceling the context
// stops the server cleanly.
func TestRunServer(t *testing.T) {
	t.Parallel()
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	done := make(chan error, 1)
	go func() { done <- runServer(ctx, listener, handler, slog.New(slog.DiscardHandler), time.Second) }()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String()+"/", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	if closeErr := response.Body.Close(); err != nil || closeErr != nil || string(body) != "ok" {
		t.Fatalf("response = %q, %v, %v", body, err, closeErr)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runServer() error = %v, want nil after cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runServer() did not return after cancellation")
	}
}

// TestRunServerCutsOffStuckRequests checks that a request still running when
// the grace period ends is canceled rather than holding shutdown open.
func TestRunServerCutsOffStuckRequests(t *testing.T) {
	t.Parallel()
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	started, canceled := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(canceled)
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runServer(ctx, listener, handler, slog.New(slog.DiscardHandler), 100*time.Millisecond) }()
	go func() {
		request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+listener.Addr().String()+"/", nil)
		if err != nil {
			return
		}
		if response, err := http.DefaultClient.Do(request); err == nil {
			_ = response.Body.Close()
		}
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "shut down") {
			t.Fatalf("runServer() error = %v, want a shutdown timeout", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runServer() did not return after the grace period")
	}
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("the stuck request's context was not canceled")
	}
}

// pageStore is a synthetic store for the pages and the API.
type pageStore struct{}

func (pageStore) Ping(context.Context) error { return nil }

func (pageStore) Vehicles(context.Context) ([]vehicle.Vehicle, error) {
	return []vehicle.Vehicle{{ID: 1, Fields: vehicle.Fields{Name: "Example Roadster", DistanceUnit: "mi", VolumeUnit: "us_gal"}}}, nil
}

func (pageStore) Vehicle(_ context.Context, id int64) (vehicle.Vehicle, error) {
	return vehicle.Vehicle{ID: id, Fields: vehicle.Fields{Name: "Example Roadster", DistanceUnit: "mi", VolumeUnit: "us_gal"}}, nil
}

func (pageStore) Fills(context.Context, int64) ([]fuel.Fill, error) { return nil, nil }

// pageStore names the site Example Garage, and saves no settings.
func (pageStore) Settings(context.Context) (site.Settings, error) {
	return site.Settings{Fields: site.Fields{SiteName: "Example Garage"}}, nil
}

func (pageStore) SaveSettings(context.Context, int64, func(*site.Fields)) (site.Settings, error) {
	return site.Settings{}, errors.New("pageStore saves no settings")
}

// pageStore refuses vehicle writes, which these tests don't make.
func (pageStore) CreateVehicle(context.Context, int64, vehicle.Fields) (vehicle.Vehicle, error) {
	return vehicle.Vehicle{}, &check.Error{Field: "name", Problem: "is required"}
}

func (pageStore) ReplaceVehicle(context.Context, int64, int64, vehicle.Fields) (vehicle.Vehicle, error) {
	return vehicle.Vehicle{}, store.ErrNotFound
}

func (pageStore) DeleteVehicle(context.Context, int64, int64) error { return store.ErrNotFound }

// pageStore holds no work records, and a write finds none to change.
func (pageStore) WorkRecords(context.Context, int64) ([]workrecord.WorkRecord, error) {
	return nil, nil
}

func (pageStore) WorkRecord(context.Context, int64) (workrecord.WorkRecord, error) {
	return workrecord.WorkRecord{}, store.ErrNotFound
}

func (pageStore) CreateWorkRecord(context.Context, int64, workrecord.Fields) (workrecord.WorkRecord, error) {
	return workrecord.WorkRecord{}, &check.Error{Field: "vehicle_id", Problem: "no such vehicle"}
}

func (pageStore) ReplaceWorkRecord(context.Context, int64, int64, workrecord.Fields) (workrecord.WorkRecord, error) {
	return workrecord.WorkRecord{}, store.ErrNotFound
}

func (pageStore) DeleteWorkRecord(context.Context, int64, int64) error { return store.ErrNotFound }

// pageStore holds no registrations, and a write finds none to change.
func (pageStore) Registrations(context.Context, int64) ([]registration.Registration, error) {
	return nil, nil
}

func (pageStore) Registration(context.Context, int64) (registration.Registration, error) {
	return registration.Registration{}, store.ErrNotFound
}

func (pageStore) CreateRegistration(context.Context, int64, registration.Fields) (registration.Registration, error) {
	return registration.Registration{}, &check.Error{Field: "vehicle_id", Problem: "no such vehicle"}
}

func (pageStore) ReplaceRegistration(context.Context, int64, int64, registration.Fields) (
	registration.Registration, error) {
	return registration.Registration{}, store.ErrNotFound
}

func (pageStore) DeleteRegistration(context.Context, int64, int64) error { return store.ErrNotFound }

// pageStore holds no readings, and refuses to add one.
func (pageStore) Readings(context.Context, files.Digest) ([]reading.Reading, error) { return nil, nil }

func (pageStore) CreateReading(context.Context, int64, files.Digest, reading.Fields) (reading.Reading, error) {
	return reading.Reading{}, &check.Error{Field: "reader", Problem: "is required"}
}

// pageStore holds no attachments, and a write finds nothing to attach to.
func (pageStore) Attachments(context.Context, attachment.OwnerType, int64) ([]attachment.Attachment, error) {
	return nil, nil
}

func (pageStore) Attachment(context.Context, int64) (attachment.Attachment, error) {
	return attachment.Attachment{}, store.ErrNotFound
}

func (pageStore) CreateAttachment(context.Context, int64, attachment.Fields, attachment.File) (attachment.Attachment, error) {
	return attachment.Attachment{}, &check.Error{Field: "owner_id", Problem: "no such vehicle"}
}

func (pageStore) ReplaceAttachment(context.Context, int64, int64, attachment.Fields, attachment.File) (
	attachment.Attachment, error) {
	return attachment.Attachment{}, store.ErrNotFound
}

func (pageStore) DeleteAttachment(context.Context, int64, int64) error { return store.ErrNotFound }

// acceptGood accepts only the bearer token "good".
type acceptGood struct{}

func (acceptGood) Authenticate(_ context.Context, token string) (account.Principal, error) {
	if token != "good" {
		return account.Principal{}, account.ErrInvalidToken
	}
	return account.Principal{Username: "tester", TokenPublicID: "0123456789abcdef"}, nil
}

// noSessions refuses every sign-in, session, and password link.
type noSessions struct{}

func (noSessions) SignIn(context.Context, string, string) (account.Started, error) {
	return account.Started{}, account.ErrSignInFailed
}

func (noSessions) Session(context.Context, string) (account.Principal, time.Time, error) {
	return account.Principal{}, time.Time{}, account.ErrInvalidSession
}

func (noSessions) EndSession(context.Context, string) error { return nil }

func (noSessions) PasswordLink(context.Context, string) (string, error) {
	return "", account.ErrInvalidLink
}

func (noSessions) SetPassword(context.Context, string, string) (string, error) {
	return "", account.ErrInvalidLink
}

// TestListenKeepsPagesOffTheAPIListener checks, through real sockets, that
// the listener that listen opens for SHADETREE_API_LISTEN answers every page
// path with the API's 401 or 404, never a page, whatever the Host header
// claims, while the one for SHADETREE_LISTEN serves both.
func TestListenKeepsPagesOffTheAPIListener(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	pages, err := web.New(pageStore{}, noSessions{}, web.Options{Location: time.UTC}, logger)
	if err != nil {
		t.Fatalf("web.New() error = %v", err)
	}
	apiHandler, err := api.New(acceptGood{}, pageStore{}, api.Options{}, logger)
	if err != nil {
		t.Fatalf("api.New() error = %v", err)
	}
	// Each address gets its own ephemeral loopback port, recorded under the
	// address listen asked for, so the test knows which socket listen opened
	// for which setting.
	cfg := config.Serve{Listen: "pages.test:8080", APIListen: "api.test:8081"}
	opened := make(map[string]string)
	open := func(ctx context.Context, address string) (net.Listener, error) {
		listener, err := listenTCP(ctx, "127.0.0.1:0")
		if err == nil {
			opened[address] = listener.Addr().String()
		}
		return listener, err
	}
	servers, err := listen(t.Context(), logger, open, cfg, pages, apiHandler)
	if err != nil {
		t.Fatalf("listen() error = %v", err)
	}
	if len(servers) != 2 || len(opened) != 2 {
		t.Fatalf("listen() opened %d listeners for %d servers, want one for each address", len(opened), len(servers))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runServers(ctx, logger, time.Second, servers...) }()

	get := func(t *testing.T, address, path, token string) (int, string) {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+path, nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		request.Host = "127.0.0.1:8080"
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, err := io.ReadAll(response.Body)
		if closeErr := response.Body.Close(); err != nil || closeErr != nil {
			t.Fatalf("read GET %s: %v, %v", path, err, closeErr)
		}
		return response.StatusCode, string(body)
	}
	apiAddress, pagesAddress := opened[cfg.APIListen], opened[cfg.Listen]
	for _, path := range []string{"/", "/signin", "/healthz", "/vehicles/1", "/static/app.css"} {
		for _, token := range []string{"", "good"} {
			code, body := get(t, apiAddress, path, token)
			want := http.StatusUnauthorized
			if token != "" {
				want = http.StatusNotFound
			}
			if code != want || strings.Contains(body, "Example") || strings.Contains(body, "ok") {
				t.Errorf("API listener GET %s with token %q = %d %q, want %d and no page", path, token, code, body, want)
			}
		}
	}
	// The client follows the fleet's redirect to the sign-in page.
	if code, body := get(t, pagesAddress, "/", ""); code != http.StatusOK || !strings.Contains(body, "Sign in · Example Garage") {
		t.Errorf("GET / = %d, want the sign-in page", code)
	}
	if code, _ := get(t, pagesAddress, "/api/v1/whoami", ""); code != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/whoami without a token = %d, want 401", code)
	}
	if code, _ := get(t, pagesAddress, "/api/v1/whoami", "good"); code != http.StatusOK {
		t.Errorf("GET /api/v1/whoami with a token = %d, want 200", code)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runServers() error = %v, want nil after cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runServers() did not return after cancellation")
	}
}

// TestListenClosesOnFailure checks that when the API listener cannot be
// opened, listen closes the loopback listener it already opened.
func TestListenClosesOnFailure(t *testing.T) {
	t.Parallel()
	cfg := config.Serve{Listen: "pages.test:8080", APIListen: "api.test:8081"}
	var pagesListener net.Listener
	open := func(ctx context.Context, address string) (net.Listener, error) {
		if address == cfg.APIListen {
			return nil, errors.New("address already in use")
		}
		listener, err := listenTCP(ctx, "127.0.0.1:0")
		pagesListener = listener
		return listener, err
	}
	handler := http.NotFoundHandler()
	if _, err := listen(t.Context(), slog.New(slog.DiscardHandler), open, cfg, handler, handler); err == nil ||
		!strings.Contains(err.Error(), "listen for the API") {
		t.Fatalf("listen() error = %v, want the API listener's failure", err)
	}
	if pagesListener == nil {
		t.Fatal("listen() did not open the loopback listener")
	}
	if err := pagesListener.Close(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("closing the loopback listener again = %v, want net.ErrClosed because listen closed it", err)
	}
}
