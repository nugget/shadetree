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
		{"missing application login", []string{"start"}, "", ""},
		{"missing migration login", []string{"migrate"}, "", ""},
		{"missing host", []string{"serve"}, databaseURL, "postgres://user:private@/db"},
		{"missing user", []string{"serve"}, databaseURL, "postgres://host/private"},
		{"missing database", []string{"serve"}, databaseURL, "postgres://user:private@host/"},
		{"invalid URL", []string{"migrate"}, databaseURL, "postgres://user:private%xx@host/db"},
		{"implicit wildcard", []string{"serve"}, "SHADETREE_LISTEN", ":8080"},
		{"other IPv6", []string{"serve"}, "SHADETREE_LISTEN", "[2001:db8::1]:8080"},
		{"other probe", []string{"health"}, "SHADETREE_LISTEN", "192.0.2.1:8080"},
		{"probe hostname", []string{"health"}, "SHADETREE_LISTEN", "private.invalid:8080"},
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
	a := dbtest.NewArchive(t)
	admin := setting(databaseURL, a.AppURL)
	for _, args := range [][]string{{"serve"}, {"user", "add", "tech"}, {"token", "issue", "tech", "test"}} {
		err := runme(ctx, io.Discard, io.Discard, args, admin)
		if !errors.Is(err, database.ErrSchemaBehind) {
			t.Fatalf("expected missing schema, got %v", err)
		}
	}
	if err := runme(ctx, io.Discard, io.Discard, []string{"migrate"}, admin); err != nil {
		t.Fatal(err)
	}
	if err := runme(ctx, io.Discard, io.Discard, []string{"serve"}, setting(databaseURL, a.OwnerURL)); err == nil || !strings.Contains(err.Error(), "ownership") {
		t.Fatalf("expected refusal to serve as owner, got %v", err)
	}
	db := dbtest.OpenPool(t, a.OwnerURL)
	var diagnostics bytes.Buffer
	writer := failingWriter{err: errors.New("private writer details")}
	err := runme(ctx, writer, &diagnostics, []string{"user", "add", "tech"}, admin)
	var id string
	if qerr := db.QueryRow(ctx, "SELECT id::text FROM users WHERE username='tech'").Scan(&id); qerr != nil {
		t.Fatal(qerr)
	}
	if err == nil || !strings.Contains(diagnostics.String(), id) || strings.Contains(diagnostics.String(), "private") {
		t.Fatal("output failure needs the created user ID without the writer error")
	}
	diagnostics.Reset()
	err = runme(ctx, writer, &diagnostics, []string{"token", "issue", "tech", "test", "2099-01-01T00:00:00Z"}, admin)
	if qerr := db.QueryRow(ctx, "SELECT id::text FROM api_tokens WHERE expires='2099-01-01T00:00:00Z'").Scan(&id); qerr != nil {
		t.Fatal(qerr)
	}
	if err == nil || !strings.Contains(diagnostics.String(), id) || strings.Contains(diagnostics.String(), "private") {
		t.Fatal("output failure needs a revocation ID without the writer error")
	}
}

func TestStartupGuards(t *testing.T) {
	t.Parallel()
	a := dbtest.NewArchive(t)
	control := dbtest.OpenPool(t, a.AdminURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	exec := func(sql string) {
		t.Helper()
		if _, err := control.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	refuse := func(command, raw, reason string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var logs bytes.Buffer
		err := runme(ctx, io.Discard, &logs, []string{command}, setting(databaseURL, raw))
		if err == nil || !strings.Contains(err.Error(), reason) || strings.Contains(logs.String(), "listening") {
			t.Fatalf("%s should refuse startup (%s), got %v", command, reason, err)
		}
	}
	refuse("start", a.AdminURL, "ownership")
	refuse("migrate", a.AdminURL, "ownership")
	exec("GRANT " + a.Owner + " TO " + a.Login + " WITH INHERIT TRUE")
	refuse("start", a.AppURL, "ownership")
	exec("GRANT " + a.Owner + " TO " + a.Login + " WITH INHERIT FALSE, SET FALSE")
	refuse("start", a.AppURL, "assume database owner")
	if err := database.RequireCurrent(t.Context(), owner); !errors.Is(err, database.ErrSchemaBehind) {
		t.Fatalf("failed startup changed the archive: %v", err)
	}
	exec("GRANT " + a.Owner + " TO " + a.Login + " WITH INHERIT FALSE, SET TRUE")
	if err := runme(t.Context(), io.Discard, io.Discard, []string{"migrate"}, setting(databaseURL, a.AppURL)); err != nil {
		t.Fatal(err)
	}
	exec("REVOKE UPDATE (caption) ON public.media_attachments FROM " + a.Login)
	refuse("serve", a.AppURL, "media and attachment grants")
	if _, err := owner.Exec(t.Context(), "REVOKE UPDATE (reading) ON public.odometer_readings FROM "+a.Login); err != nil {
		t.Fatal(err)
	}
	refuse("serve", a.AppURL, "odometer and fuel grants")
	if _, err := owner.Exec(t.Context(), "REVOKE UPDATE (display_name) ON public.vehicles FROM "+a.Login); err != nil {
		t.Fatal(err)
	}
	refuse("serve", a.AppURL, "vehicle and retry receipt grants")
	refuse("start", a.AppURL, "vehicle and retry receipt grants")
	if _, err := owner.Exec(t.Context(), "INSERT INTO public.schema_migrations(version,name) VALUES (9999,'9999_future.sql')"); err != nil {
		t.Fatal(err)
	}
	refuse("start", a.AppURL, "newer than this binary")
}
