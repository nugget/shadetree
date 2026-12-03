package main

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/config"
)

// TestHealth runs `health` against a stand-in server for each answer, and
// against addresses it must not or cannot reach.
func TestHealth(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatalf("test server address: %v", err)
	}
	tests := []struct {
		name    string
		listen  string
		dataDir string
		wantOut string
		wantErr string
	}{
		{name: "healthy", listen: server.Listener.Addr().String(), wantOut: "ok\n"},
		{name: "healthy with a data directory", listen: server.Listener.Addr().String(), dataDir: "/data", wantOut: "ok\n"},
		// Port 1 is outside every ephemeral range, so nothing answers there.
		{name: "nothing listening", listen: "127.0.0.1:1", wantErr: "health check"},
		// serve listening on every interface is checked over loopback.
		{name: "every interface", listen: ":" + port, wantOut: "ok\n"},
		{name: "unspecified IPv4 address", listen: "0.0.0.0:" + port, wantOut: "ok\n"},
		{name: "a host name", listen: "localhost:8080", wantErr: config.ListenEnv},
		// serve would refuse it, so health does too, though the server answers.
		{name: "a relative data directory", listen: server.Listener.Addr().String(), dataDir: "data", wantErr: config.DataDirEnv},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			err := runme(t.Context(), &stdout, &stderr, []string{"health"},
				mapEnv(map[string]string{config.ListenEnv: test.listen, config.DataDirEnv: test.dataDir}))
			if test.wantErr == "" {
				if err != nil || stdout.String() != test.wantOut {
					t.Fatalf("runme(health) = %v with output %q, want nil and %q", err, stdout.String(), test.wantOut)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("runme(health) error = %v, want one mentioning %q", err, test.wantErr)
			}
			if stdout.Len() != 0 {
				t.Errorf("output = %q, want nothing on failure", stdout.String())
			}
		})
	}
}

// TestHealthUnhealthy checks that a 503 from the server fails `health` and
// names the status, using a server that answers 503 to every request.
func TestHealthUnhealthy(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	var stdout, stderr bytes.Buffer
	err := runme(t.Context(), &stdout, &stderr, []string{"health"},
		mapEnv(map[string]string{config.ListenEnv: server.Listener.Addr().String()}))
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("runme(health) error = %v, want one naming 503", err)
	}
}
