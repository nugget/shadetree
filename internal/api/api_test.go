package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestHealth(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	var logs bytes.Buffer
	handler := New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	probe := func(peer string, want int) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), "GET", "/healthz", nil)
		req.RemoteAddr = peer
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want || rec.Header().Get("Cache-Control") != "no-store" || rec.Body.Len() != 0 || logs.Len() != 0 {
			t.Fatalf("expected only the probe status %d, got %d", want, rec.Code)
		}
	}
	probe("192.0.2.1:8080", http.StatusNotFound)
	probe("bad-address", http.StatusNotFound)
	probe("127.0.0.1:4567", http.StatusNoContent)
	probe("[::1]:4567", http.StatusNoContent)
	db.Close()
	probe("127.0.0.1:4567", http.StatusServiceUnavailable)
}

func TestFleetAccess(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(ctx, `INSERT INTO users(username) VALUES ('reader');
		INSERT INTO vehicles(display_name) VALUES ('private vehicle')`); err != nil {
		t.Fatal(err)
	}
	_, secret, err := store.IssueToken(ctx, db, "reader", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	auth := "Bearer " + secret
	var logs bytes.Buffer
	handler := New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	const path = "/api/v1/vehicles"
	for _, tc := range []struct {
		name   string
		method string
		url    string
		auth   []string
		body   string
		status int
	}{
		{"anonymous", "GET", path, nil, "", 401},
		{"unknown", "GET", path, []string{"Bearer unknown"}, "", 401},
		{"wrong scheme", "GET", path, []string{"Basic " + secret}, "", 401},
		{"duplicate", "GET", path, []string{auth, auth}, "", 401},
		{"combined", "GET", path, []string{auth + ", " + auth}, "", 401},
		{"empty", "GET", path, []string{"Bearer "}, "", 401},
		{"query credential", "GET", path + "?access_token=" + secret, nil, "", 401},
		{"cookie", "GET", path, nil, "", 401},
		{"scheme case", "GET", path, []string{"bearer  " + secret}, "", 200},
		{"unsupported filter", "GET", path + "?all=true", []string{auth}, "", 400},
		{"body", "GET", path, []string{auth}, "untrusted body", 400},
		{"missing key", "POST", path, []string{auth}, "", 400},
		{"credentials", "GET", "/api/v1/api_tokens", []string{auth}, "", 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.url, strings.NewReader(tc.body))
			for _, value := range tc.auth {
				req.Header.Add("Authorization", value)
			}
			if tc.name == "cookie" {
				req.Header.Set("Cookie", "token="+secret)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status || strings.Contains(rec.Body.String(), secret) ||
				strings.Contains(rec.Body.String(), "private vehicle") != (tc.status == 200) {
				t.Fatalf("unexpected response, status %d, want %d", rec.Code, tc.status)
			}
			if tc.status == 401 && (rec.Header().Get("WWW-Authenticate") != `Bearer realm="shadetree"` ||
				rec.Body.String() != "{\"error\":\"Unauthorized\"}\n") {
				t.Fatal("expected a uniform bearer challenge")
			}
		})
	}
	if logs.Len() != 0 {
		t.Fatal("unexpected request or credential logging")
	}
}

func TestDatabaseFailure(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	var logs bytes.Buffer
	handler := New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	// A missing table is a service fault, not a bad credential.
	if _, err := db.Exec(t.Context(), "ALTER TABLE api_tokens RENAME TO unavailable"); err != nil {
		t.Fatal(err)
	}
	const secret = "sensitive-value"
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	for _, tc := range []struct {
		ctx    context.Context
		status int
	}{
		{t.Context(), http.StatusInternalServerError},
		{ctx, http.StatusServiceUnavailable},
	} {
		req := httptest.NewRequestWithContext(tc.ctx, "GET", "/api/v1/vehicles", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status || rec.Header().Get("WWW-Authenticate") != "" {
			t.Fatalf("got status %d, want %d", rec.Code, tc.status)
		}
		for _, s := range []string{"api_tokens", secret, "SQLSTATE"} {
			if strings.Contains(rec.Body.String(), s) || strings.Contains(logs.String(), s) {
				t.Fatal("database diagnostics or credentials exposed")
			}
		}
	}
}
