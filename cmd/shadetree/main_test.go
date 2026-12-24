package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"slices"
	"testing"

	"github.com/nugget/shadetree/internal/buildinfo"
)

func TestClearPostgresEnv(t *testing.T) {
	t.Parallel()
	env := []string{"SHADETREE_DATABASE_URL=keep", "PGPORT=55432", "PGPASSWORD=private=value", "PGSERVICE=", "HOME=keep"}
	var cleared []string
	err := clearPostgresEnv(env, func(name string) error {
		cleared = append(cleared, name)
		return nil
	})
	if err != nil || !slices.Equal(cleared, []string{"PGPORT", "PGPASSWORD", "PGSERVICE"}) {
		t.Fatal("expected only PostgreSQL settings to be cleared by name")
	}
	err = clearPostgresEnv(env, func(string) error { return errors.New("private failure") })
	if err == nil || err.Error() != "cannot clear inherited PostgreSQL settings" {
		t.Fatal("failure must stop startup without disclosing environment details")
	}
}

func TestRunme(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// wantErr is the exact error text, or empty for success.
		wantErr string
	}{
		{name: "version", args: []string{"version"}},
		{name: "missing command", wantErr: usage},
		{name: "unknown command", args: []string{"frobnicate"}, wantErr: usage},
		{name: "extra argument", args: []string{"version", "extra"}, wantErr: usage},
		{name: "extra server argument", args: []string{"serve", "extra"}, wantErr: usage},
		{name: "legacy importer", args: []string{"import", "roadtrip"}, wantErr: usage},
		{name: "missing role", args: []string{"user", "set-role", "tech"}, wantErr: usage},
		{name: "unrecognized role", args: []string{"user", "set-role", "tech", "--other"}, wantErr: usage},
		{name: "conflicting roles", args: []string{"user", "add", "tech", "--admin", "--viewer"}, wantErr: usage},
		{name: "missing username", args: []string{"user", "add"}, wantErr: usage},
		{name: "only flag", args: []string{"user", "add", "--admin"}, wantErr: usage},
		{name: "misplaced flag", args: []string{"user", "add", "--admin", "tech"}, wantErr: usage},
		{name: "unknown flag", args: []string{"user", "add", "tech", "--root"}, wantErr: usage},
		{name: "extra flag", args: []string{"user", "add", "tech", "--admin", "--admin"}, wantErr: usage},
		{name: "invalid token ID", args: []string{"token", "revoke", "private"}, wantErr: usage},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var output, diagnostics bytes.Buffer
			err := runme(context.Background(), &output, &diagnostics, test.args, noEnv)
			if test.wantErr != "" {
				if err == nil || err.Error() != test.wantErr {
					t.Fatalf("runme() error = %v, want %q", err, test.wantErr)
				}
				if output.Len() != 0 {
					t.Fatalf("invalid command wrote %q", output.String())
				}
				assertCommandError(t, &diagnostics, err.Error())
				return
			}
			if err != nil {
				t.Fatalf("runme() error = %v, want nil", err)
			}
			if diagnostics.Len() != 0 {
				t.Fatalf("successful command wrote diagnostics %q", diagnostics.String())
			}
			var got buildinfo.Info
			decoder := json.NewDecoder(&output)
			if err := decoder.Decode(&got); err != nil {
				t.Fatalf("decode version output: %v", err)
			}
			if got != buildinfo.Read() || got.Version == "" || got.GoVersion != runtime.Version() {
				t.Fatalf("version output = %+v, want the build identity %+v", got, buildinfo.Read())
			}
			if err := decoder.Decode(new(buildinfo.Info)); !errors.Is(err, io.EOF) {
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

func noEnv(string) string { panic("unexpected environment lookup") }

type failingWriter struct{ err error }

func (writer failingWriter) Write([]byte) (int, error) { return 0, writer.err }

// TestStartupLogsBuild checks that start and serve name the build in their
// first event, before a configuration check can refuse startup.
func TestStartupLogsBuild(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"start", "serve"} {
		var logs bytes.Buffer
		getenv := func(key string) string {
			if key == "SHADETREE_LISTEN" {
				return "192.0.2.1:8080"
			}
			return ""
		}
		if err := runme(t.Context(), io.Discard, &logs, []string{command}, getenv); err == nil {
			t.Fatalf("%s accepted a remote listener", command)
		}
		var event struct {
			Message string         `json:"msg"`
			Build   buildinfo.Info `json:"build"`
		}
		if err := json.NewDecoder(&logs).Decode(&event); err != nil {
			t.Fatalf("decode %s startup event: %v", command, err)
		}
		if event.Message != "starting" || event.Build != buildinfo.Read() {
			t.Fatalf("%s startup event = %+v, want the build identity %+v", command, event, buildinfo.Read())
		}
	}
}
