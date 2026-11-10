package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/config"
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
