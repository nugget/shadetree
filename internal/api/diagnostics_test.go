package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

// Keep diagnostics with the owning test, including failures in its subtests.
// The test runner suppresses output from passing tests unless run verbosely.
func fixtureLogger(t *testing.T) *slog.Logger {
	t.Helper()
	return slog.New(slog.NewJSONHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
}

func TestUploadDiagnostics(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	// Fail inside the insert after the receipt claim. The driver includes
	// the trigger's private message and SQL in its diagnostics.
	if _, err := db.Exec(ctx, `INSERT INTO users(username) VALUES ('editor');
		CREATE FUNCTION interrupt_upload() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'private detail' USING ERRCODE='57014'; END $$;
		CREATE TRIGGER interrupt BEFORE INSERT ON media FOR EACH ROW EXECUTE FUNCTION interrupt_upload()`); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(ctx, db, "editor", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	h := New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	var last string
	for _, tc := range []struct {
		operation, stage, state string
		status                  int
	}{
		{"create", "insert", "57014", 503},
		{"recheck_access", "", "42P01", 500},
	} {
		logs.Reset()
		body, typ := multipartBody(t, "file", "private bytes")
		r := httptest.NewRequestWithContext(ctx, "POST", mediaPath, body)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", typ)
		r.Header.Set("Idempotency-Key", testKey)
		r.Header.Set("X-Request-ID", "private-client-id")
		if tc.operation == "recheck_access" {
			r.Body = &beforeRead{r.Body, func() {
				if _, err := db.Exec(ctx, "ALTER TABLE api_tokens RENAME TO unavailable"); err != nil {
					t.Fatal(err)
				}
			}}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		id := rec.Header().Get("X-Request-ID")
		if id == "" || id == last || rec.Code != tc.status {
			t.Fatalf("%s: expected a fresh request ID and status %d, got status %d", tc.operation, tc.status, rec.Code)
		}
		last = id
		for _, secret := range []string{token, testKey, "private", "interrupt_upload", "api_tokens"} {
			if strings.Contains(logs.String(), secret) || strings.Contains(rec.Body.String(), secret) {
				t.Fatal("leaked an upload, credential, client header or driver detail")
			}
		}
		var event map[string]any
		if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
			t.Fatalf("expected one JSON event: %v", err)
		}
		if event["level"] != "ERROR" || event["route"] != uploadPattern || event["request_id"] != id ||
			event["operation"] != tc.operation || event["cause"] != "postgres" || event["sqlstate"] != tc.state ||
			event["status"] != float64(tc.status) || event["budget_ms"] != float64(databaseTimeout.Milliseconds()) {
			t.Fatalf("incorrect upload diagnostic: %v", event)
		}
		elapsed, ok := event["elapsed_ms"].(float64)
		budget, measured := event["budget_elapsed_ms"].(float64)
		if !ok || !measured || elapsed < budget || budget < 0 {
			t.Fatalf("invalid request timing: %v", event)
		}
		if tc.stage == "" {
			if event["stage"] != nil || event["stage_elapsed_ms"] != nil {
				t.Fatal("reported a transaction during access recheck")
			}
		} else if ms, ok := event["stage_elapsed_ms"].(float64); !ok || ms < 0 || ms > budget || event["stage"] != tc.stage {
			t.Fatalf("incorrect transaction stage: %v", event)
		}
	}
}

func TestRequestInterruption(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	var logs bytes.Buffer
	h := New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	deadline, stop := context.WithTimeout(t.Context(), 0)
	defer stop()
	shutdown, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx          context.Context
		cause, level string
	}{
		{deadline, "deadline_exceeded", "ERROR"},
		{WithServerShutdown(shutdown), "server_shutdown", "INFO"},
	} {
		logs.Reset()
		r := httptest.NewRequestWithContext(tc.ctx, "GET", fleetPath, nil)
		r.Header.Set("Authorization", "Bearer synthetic")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		var event map[string]any
		if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event["cause"] != tc.cause ||
			event["operation"] != "authenticate" || event["level"] != tc.level || rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected %s during authentication, got %d, %v", tc.cause, rec.Code, event)
		}
		if tc.ctx == deadline && event["budget_ms"] != float64(0) {
			t.Fatal("expired parent deadline did not shorten authentication budget")
		}
	}
}

func TestDebugRequests(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(ctx, "INSERT INTO users(username) VALUES ('editor')"); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(ctx, db, "editor", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	h := New(db, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	id := sendFile(t, h, 201, token, testKey, "file", "private bytes")
	rec := request(t, h, 400, "GET", mediaPath+"/"+id+"?private=query", token, "", "")
	for _, secret := range []string{id, token, testKey, "private", "query"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("debug logging exposed private data")
		}
	}
	var events []map[string]any
	decoder := json.NewDecoder(&logs)
	for decoder.More() {
		var event map[string]any
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event["level"] != "DEBUG" || event["elapsed_ms"] == nil || event["request_id"] == nil {
			t.Fatalf("incomplete debug event: %v", event)
		}
		events = append(events, event)
	}
	if len(events) != 3 || events[0]["body_read_ms"] == nil || events[0]["request_id"] != events[1]["request_id"] ||
		events[1]["status"] != float64(201) || events[2]["request_id"] != rec.Header().Get("X-Request-ID") ||
		events[2]["route"] != "GET /api/v1/media/{id}" || events[2]["status"] != float64(400) {
		t.Fatalf("incorrect correlation or status: %v", events)
	}
}
