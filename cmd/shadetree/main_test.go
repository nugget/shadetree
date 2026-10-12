package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantError bool
	}{
		{name: "version", args: []string{"version"}},
		{name: "missing command", wantError: true},
		{name: "unsupported command", args: []string{"serve"}, wantError: true},
		{name: "extra argument", args: []string{"version", "extra"}, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var output bytes.Buffer
			err := run(test.args, &output)
			if (err != nil) != test.wantError {
				t.Fatalf("run() error = %v, want error %v", err, test.wantError)
			}
			if test.wantError {
				if output.Len() != 0 {
					t.Fatalf("invalid command wrote %q", output.String())
				}
				return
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

func TestRunOutputError(t *testing.T) {
	t.Parallel()
	cause := errors.New("output unavailable")
	if err := run([]string{"version"}, failingWriter{err: cause}); !errors.Is(err, cause) {
		t.Fatalf("run() error = %v, want wrapped %v", err, cause)
	}
}

type failingWriter struct{ err error }

func (writer failingWriter) Write([]byte) (int, error) { return 0, writer.err }
