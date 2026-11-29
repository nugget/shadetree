package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api"
	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/web"
)

func TestServeRefusesNonLoopbackAddress(t *testing.T) {
	t.Parallel()
	env := mapEnv(map[string]string{
		config.DatabaseURLEnv: "postgres://u@127.0.0.1:1/x", config.TimezoneEnv: "UTC", config.ListenEnv: "0.0.0.0:8080",
	})
	var output, diagnostics bytes.Buffer
	err := runme(t.Context(), &output, &diagnostics, []string{"serve"}, env)
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("runme(serve) error = %v, want a loopback refusal", err)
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

func (pageStore) Vehicles(context.Context) ([]store.Vehicle, error) {
	return []store.Vehicle{{ID: 1, Name: "Example Roadster", DistanceUnit: "mi", VolumeUnit: "us_gal"}}, nil
}

func (pageStore) Vehicle(_ context.Context, id int64) (store.Vehicle, error) {
	return store.Vehicle{ID: id, Name: "Example Roadster", DistanceUnit: "mi", VolumeUnit: "us_gal"}, nil
}

func (pageStore) Fills(context.Context, int64) ([]store.Fill, error) { return nil, nil }

// acceptGood accepts only the bearer token "good".
type acceptGood struct{}

func (acceptGood) Authenticate(_ context.Context, token string) (account.Principal, error) {
	if token != "good" {
		return account.Principal{}, account.ErrInvalidToken
	}
	return account.Principal{Username: "tester", TokenPublicID: "0123456789abcdef"}, nil
}

// TestRoutesKeepPagesOnLoopback checks the rule that keeps the pages, which
// have no sign-in, off the API listener: the API-only handler answers every
// page path with the API's 401 or 404, never a page, whatever the Host
// header claims, while the loopback handler serves both.
func TestRoutesKeepPagesOnLoopback(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	pages, err := web.New(pageStore{}, web.Options{Garage: "Example Garage", Location: time.UTC}, logger)
	if err != nil {
		t.Fatalf("web.New() error = %v", err)
	}
	apiHandler, err := api.New(acceptGood{}, pageStore{}, logger)
	if err != nil {
		t.Fatalf("api.New() error = %v", err)
	}
	loopback, apiOnly := routes(pages, apiHandler)
	get := func(t *testing.T, h http.Handler, path, token string) (int, string) {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		r.Host = "127.0.0.1:8080"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, path := range []string{"/", "/healthz", "/vehicles/1", "/static/app.css"} {
		for _, token := range []string{"", "good"} {
			code, body := get(t, apiOnly, path, token)
			want := http.StatusUnauthorized
			if token != "" {
				want = http.StatusNotFound
			}
			if code != want || strings.Contains(body, "Example") || strings.Contains(body, "ok") {
				t.Errorf("API listener GET %s with token %q = %d %q, want %d and no page", path, token, code, body, want)
			}
		}
	}
	if code, body := get(t, loopback, "/", ""); code != http.StatusOK || !strings.Contains(body, "Example Garage") {
		t.Errorf("loopback GET / = %d, want the fleet page", code)
	}
	if code, _ := get(t, loopback, "/api/v1/whoami", ""); code != http.StatusUnauthorized {
		t.Errorf("loopback GET /api/v1/whoami without a token = %d, want 401", code)
	}
	if code, _ := get(t, loopback, "/api/v1/whoami", "good"); code != http.StatusOK {
		t.Errorf("loopback GET /api/v1/whoami with a token = %d, want 200", code)
	}
}
