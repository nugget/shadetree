package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

// TestServeChecksTheFileStore runs serve with a data directory that holds a
// stale temporary file and a fresh one. serve must check the store before
// it migrates, remove only the stale file, and then serve.
func TestServeChecksTheFileStore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "tmp"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	stale, fresh := filepath.Join(dir, "tmp", rand.Text()), filepath.Join(dir, "tmp", rand.Text())
	for _, path := range []string{stale, fresh} {
		if err := os.WriteFile(path, []byte("synthetic"), 0o600); err != nil {
			t.Fatalf("write a temporary file: %v", err)
		}
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	addresses := make(chan string, 2)
	open := func(ctx context.Context, _ string) (net.Listener, error) {
		listener, err := listenTCP(ctx, "127.0.0.1:0")
		if err == nil {
			addresses <- listener.Addr().String()
		}
		return listener, err
	}
	env := mapEnv(map[string]string{
		config.DatabaseURLEnv: dbtest.NewDatabase(t), config.TimezoneEnv: "UTC", config.DataDirEnv: dir,
	})
	// serve's goroutines write the log, and the test reads it only once
	// serve has returned.
	var diagnostics bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serveWith(ctx, slog.New(slog.NewJSONHandler(&diagnostics, nil)), env, serveDeps{listen: open, clock: systemClock{}})
	}()
	select {
	case <-addresses:
	case err := <-done:
		t.Fatalf("serve stopped before listening: %v\n%s", err, diagnostics.String())
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not start listening")
	}
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the stale temporary file is still there: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("serve removed a fresh temporary file: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, "sha256")); err != nil || !info.IsDir() {
		t.Errorf("serve did not create sha256/: %v", err)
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

	var messages []string
	removed := -1
	decoder := json.NewDecoder(&diagnostics)
	for {
		var event struct {
			Msg     string `json:"msg"`
			Removed *int   `json:"stale_files_removed"`
		}
		err := decoder.Decode(&event)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("decode the log: %v", err)
		}
		messages = append(messages, event.Msg)
		if event.Removed != nil {
			removed = *event.Removed
		}
	}
	checked, migrated := slices.Index(messages, "file store checked"), slices.Index(messages, "migration applied")
	if checked < 0 || migrated < checked || removed != 1 {
		t.Errorf("events %q with stale_files_removed %d; want the file store checked, with 1 removed, before any migration",
			messages, removed)
	}
}

// TestServeRefusesAnUnusableDataDir checks that serve stops, before it
// migrates, with an error that names the setting and not the directory,
// when it can't use the data directory.
func TestServeRefusesAnUnusableDataDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// dir returns the data directory, made inside a new temporary
		// directory.
		dir     func(t *testing.T) string
		wantErr string
	}{
		{name: "a missing directory", wantErr: "no such file or directory", dir: func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "missing")
		}},
		{name: "a directory serve can't write", wantErr: "permission denied", dir: func(t *testing.T) string {
			dir := t.TempDir()
			readOnly(t, dir)
			return dir
		}},
		{name: "a tmp serve can't write", wantErr: "probe", dir: func(t *testing.T) string {
			dir := t.TempDir()
			for _, sub := range []string{"sha256", "tmp"} {
				if err := os.Mkdir(filepath.Join(dir, sub), 0o750); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
			}
			readOnly(t, filepath.Join(dir, "tmp"))
			return dir
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			dir := test.dir(t)
			url := dbtest.NewDatabase(t)
			env := mapEnv(map[string]string{config.DatabaseURLEnv: url, config.TimezoneEnv: "UTC", config.DataDirEnv: dir})
			var output, diagnostics bytes.Buffer
			err := runme(t.Context(), &output, &diagnostics, []string{"serve"}, env)
			if err == nil || !strings.HasPrefix(err.Error(), config.DataDirEnv+": ") || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("runme(serve) error = %v, want one naming %s and mentioning %q", err, config.DataDirEnv, test.wantErr)
			}
			if strings.Contains(diagnostics.String(), dir) {
				t.Errorf("serve's log names the data directory:\n%s", diagnostics.String())
			}
			if err := database.RequireCurrent(t.Context(), dbtest.OpenPool(t, url)); !errors.Is(err, database.ErrSchemaBehind) {
				t.Errorf("RequireCurrent() after serve refused = %v, want ErrSchemaBehind: serve migrated first", err)
			}
		})
	}
}

// readOnly makes dir, an empty directory, read-only. The test can still
// remove it, since removing an empty directory takes only its parent's
// write access. Root writes past permissions, so the test is skipped when it
// runs as root.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can write to any directory")
	}
	if err := os.Chmod(dir, 0o400); err != nil {
		t.Fatalf("chmod: %v", err)
	}
}
