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
		if !strings.Contains(logs.String(), `"operation":"authenticate"`) || !strings.Contains(logs.String(), `"route":"GET /api/v1/vehicles"`) {
			t.Fatal("missing authentication diagnostics")
		}
		for _, s := range []string{"api_tokens", secret, "SQLSTATE"} {
			if strings.Contains(rec.Body.String(), s) || strings.Contains(logs.String(), s) {
				t.Fatal("database diagnostics or credentials exposed")
			}
		}
		logs.Reset()
	}
}

func TestHistoryDiagnostics(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(ctx, `INSERT INTO users(username) VALUES ('reader');
		DROP VIEW public.fuel_fill_prices`); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(ctx, db, "reader", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	h := New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	resp := request(t, h, 500, "GET", fillList+"?offset=4567", token, "", "")
	if resp.Body.String() != "{\"error\":\"Internal Server Error\"}\n" {
		t.Fatal("database error exposed diagnostics")
	}
	for _, field := range []string{`"route":"GET /api/v1/vehicles/{id}/fuel-fills"`, `"operation":"list"`, `"status":500`, `"sqlstate":"42P01"`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("missing log field %s", field)
		}
	}
	for _, value := range []string{carID, "offset", token, "fuel_fill_prices", "does not exist"} {
		if strings.Contains(logs.String(), value) {
			t.Fatal("database log exposed request or driver detail")
		}
	}

	logs.Reset()
	canceled, cancel := context.WithCancel(WithServerShutdown(ctx))
	cancel()
	req := httptest.NewRequestWithContext(canceled, "GET", fillList, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code >= 500 || rec.Body.Len() != 0 || logs.Len() != 0 {
		t.Fatal("client cancellation reported a server failure")
	}
}

func TestValidationDetail(t *testing.T) {
	t.Parallel()
	h, _, tech, _ := historyFixture(t)
	for _, tc := range []struct{ path, body, detail string }{
		{fleetPath, `{"vin":"private"}`, "vehicle needs a display name"},
		{readingPath, strings.Replace(standalone, `"mi"`, `"private"`, 1), "odometer reading unit must be mi or km"},
		{fillPath, strings.Replace(minimalFill, "25,", "0,", 1) + `,"station":"private"}`, "volume must be positive with at most 5 whole digits and 4 decimal places"},
		{fillPath, minimalFill + `,"odometer":{"reading":-1,"unit":"mi"}}`, "odometer reading must be finite and nonnegative"},
		{fillPath, minimalFill + `,"notes":"private\u0000"}`, "text fields cannot contain a zero byte"},
	} {
		resp := request(t, h, 422, "POST", tc.path, tech, testKey, tc.body)
		if strings.TrimSpace(resp.Body.String()) != `{"error":"Unprocessable Entity","detail":"`+tc.detail+`"}` {
			t.Errorf("wrong validation response for %s", tc.detail)
		}
	}
	id := createdID(t, h, readingPath, tech, testKey, standalone)
	body := minimalFill + `,"odometer_reading_id":"` + id + `"}`
	createdID(t, h, fillPath, tech, fillKey, body)
	resp := request(t, h, 422, "POST", fillPath, tech, nextKey, body)
	if strings.TrimSpace(resp.Body.String()) != `{"error":"Unprocessable Entity","detail":"this odometer reading already belongs to a fill"}` {
		t.Fatal("expected a safe duplicate link explanation")
	}
}
