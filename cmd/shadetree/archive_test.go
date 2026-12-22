package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestConfiguration(t *testing.T) {
	for _, tt := range []struct {
		name  string
		args  []string
		key   string
		value string
	}{
		{"missing reader", []string{"serve"}, adminURL, "private"},
		{"missing owner", []string{"migrate"}, readerURL, "private"},
		{"missing host", []string{"serve"}, readerURL, "postgres://user:private@/db"},
		{"missing user", []string{"serve"}, readerURL, "postgres://host/private"},
		{"missing database", []string{"serve"}, readerURL, "postgres://user:private@host/"},
		{"invalid URL", []string{"migrate"}, adminURL, "postgres://user:private%xx@host/db"},
		{"public IPv4", []string{"serve"}, "SHADETREE_LISTEN", "0.0.0.0:8080"},
		{"public IPv6", []string{"serve"}, "SHADETREE_LISTEN", "[::]:8080"},
		{"missing name", []string{"token", "issue", "private"}, "", ""},
		{"invalid expiry", []string{"token", "issue", "tech", "name", "private"}, "", ""},
		{"excess precision", []string{"token", "issue", "tech", "name", "2028-01-01T00:00:00.0000001Z"}, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := runme(t.Context(), &stdout, &stderr, tt.args, setting(tt.key, tt.value))
			if err == nil || stdout.Len() != 0 || strings.Contains(stderr.String(), "private") {
				t.Fatal("invalid configuration accepted or echoed")
			}
			if tt.key == "SHADETREE_LISTEN" && !strings.Contains(err.Error(), tt.key) {
				t.Fatal("invalid listener reached database setup")
			}
		})
	}
}

func TestArchiveBoundary(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	raw := dbtest.NewDatabase(t)
	admin := setting(adminURL, raw)
	for _, args := range [][]string{{"serve"}, {"token", "issue", "tech", "test"}} {
		err := runme(ctx, io.Discard, io.Discard, args, func(key string) string {
			if key == adminURL || key == readerURL {
				return raw
			}
			return ""
		})
		if !errors.Is(err, database.ErrSchemaBehind) {
			t.Fatalf("expected missing schema, got %v", err)
		}
	}
	if err := runme(ctx, io.Discard, io.Discard, []string{"migrate"}, admin); err != nil {
		t.Fatal(err)
	}
	if err := runme(ctx, io.Discard, io.Discard, []string{"serve"}, setting(readerURL, raw)); err == nil || !strings.Contains(err.Error(), "ownership") {
		t.Fatalf("expected refusal to serve as owner, got %v", err)
	}
	db := dbtest.OpenPool(t, raw)
	if _, err := db.Exec(ctx, `INSERT INTO users(username) VALUES ('tech')`); err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	writer := failingWriter{err: errors.New("private writer details")}
	err := runme(ctx, writer, &diagnostics, []string{"token", "issue", "tech", "test", "2099-01-01T00:00:00Z"}, admin)
	var id string
	if qerr := db.QueryRow(ctx, "SELECT id::text FROM api_tokens WHERE expires='2099-01-01T00:00:00Z'").Scan(&id); qerr != nil {
		t.Fatal(qerr)
	}
	if err == nil || !strings.Contains(diagnostics.String(), id) || strings.Contains(diagnostics.String(), "private") {
		t.Fatal("output failure needs a revocation ID without the writer error")
	}
}
