package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"testing"
)

func TestRunme(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantError bool
	}{
		{name: "version", args: []string{"version"}},
		{name: "missing command", wantError: true},
		{name: "unsupported command", args: []string{"serve"}, wantError: true},
		{name: "extra argument", args: []string{"version", "extra"}, wantError: true},
		{name: "unsupported import source", args: []string{"import", "roadtrip"}, wantError: true},
		{name: "import without configuration", args: []string{"import", "lubelogger"}, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var output, diagnostics bytes.Buffer
			err := runme(context.Background(), &output, &diagnostics, test.args, noEnv)
			if (err != nil) != test.wantError {
				t.Fatalf("runme() error = %v, want error %v", err, test.wantError)
			}
			if test.wantError {
				if output.Len() != 0 {
					t.Fatalf("invalid command wrote %q", output.String())
				}
				assertCommandError(t, &diagnostics, err.Error())
				return
			}
			if diagnostics.Len() != 0 {
				t.Fatalf("successful command wrote diagnostics %q", diagnostics.String())
			}
			var got identity
			decoder := json.NewDecoder(&output)
			if err := decoder.Decode(&got); err != nil {
				t.Fatalf("decode version output: %v", err)
			}
			if got.Version == "" || got.GoVersion != runtime.Version() {
				t.Fatalf("incomplete build identity: %+v", got)
			}
			if err := decoder.Decode(new(identity)); !errors.Is(err, io.EOF) {
				t.Fatalf("expected one JSON value, got %v", err)
			}
		})
	}
}

func TestRunmeOutputError(t *testing.T) {
	t.Parallel()
	cause := errors.New("output unavailable")
	var diagnostics bytes.Buffer
	err := runme(context.Background(), failingWriter{err: cause}, &diagnostics, []string{"version"}, noEnv)
	if !errors.Is(err, cause) {
		t.Fatalf("runme() error = %v, want wrapped %v", err, cause)
	}
	assertCommandError(t, &diagnostics, err.Error())
}

func TestRunmeCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var output, diagnostics bytes.Buffer
	err := runme(ctx, &output, &diagnostics, []string{"version"}, noEnv)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runme() error = %v, want context cancellation", err)
	}
	if output.Len() != 0 {
		t.Fatalf("canceled command wrote %q", output.String())
	}
	assertCommandError(t, &diagnostics, err.Error())
}

func assertCommandError(t *testing.T, diagnostics *bytes.Buffer, wantError string) {
	t.Helper()
	var event struct {
		Level   string `json:"level"`
		Message string `json:"msg"`
		Error   string `json:"error"`
	}
	decoder := json.NewDecoder(diagnostics)
	if err := decoder.Decode(&event); err != nil {
		t.Fatalf("decode command diagnostic: %v", err)
	}
	if event.Level != "ERROR" || event.Message != "command failed" || event.Error != wantError {
		t.Fatalf("unexpected command diagnostic: %+v", event)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		t.Fatalf("expected one diagnostic, got %v", err)
	}
}

func noEnv(string) string { return "" }

type failingWriter struct{ err error }

func (writer failingWriter) Write([]byte) (int, error) { return 0, writer.err }

// TestBuildIdentityLinkTimeValues checks the values an image build sets with
// -ldflags. It changes package variables, so it does not run in parallel.
func TestBuildIdentityLinkTimeValues(t *testing.T) {
	saved := []string{version, revision}
	t.Cleanup(func() { version, revision = saved[0], saved[1] })
	version, revision = "v0.0.1", "abc123"
	if got := buildIdentity(); got.Version != "v0.0.1" || got.Revision != "abc123" {
		t.Fatalf("buildIdentity() = %+v, want version v0.0.1 and revision abc123", got)
	}
}
