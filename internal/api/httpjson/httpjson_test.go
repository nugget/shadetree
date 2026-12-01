package httpjson_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/store"
)

// input is a synthetic route input with the shapes that decoding errors
// name: a string, an integer, and a list of objects.
type input struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Items []struct {
		Kind string `json:"kind"`
	} `json:"items"`
}

// respond runs fn with a Responder that logs to the returned buffer.
func respond(t *testing.T, r *http.Request, fn func(httpjson.Responder, http.ResponseWriter, *http.Request)) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var log bytes.Buffer
	w := httptest.NewRecorder()
	fn(httpjson.NewResponder(slog.New(slog.NewJSONHandler(&log, nil))), w, r)
	return w, log.String()
}

func TestDecode(t *testing.T) {
	t.Parallel()
	const jsonType = "application/json"
	tests := []struct {
		name        string
		contentType string
		body        string
		limit       int64 // the server's body cap; 0 for none
		wantStatus  int   // 0 when Decode should succeed
		wantBody    string
	}{
		{name: "an object", contentType: jsonType, body: `{"name": "x", "count": 2, "items": [{"kind": "a"}]}`},
		{name: "a charset", contentType: "application/json; charset=utf-8", body: `{}`},
		{name: "white space after", contentType: jsonType, body: "{}\n\t "},
		{name: "another media type", contentType: "text/plain", body: `{}`, wantStatus: http.StatusUnsupportedMediaType,
			wantBody: `{"error":"unsupported_media_type"}`},
		{name: "no media type", body: `{}`, wantStatus: http.StatusUnsupportedMediaType},
		{name: "an unknown key", contentType: jsonType, body: `{"name": "x", "bogus": 2}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: unknown field \"bogus\""}`},
		{name: "malformed JSON", contentType: jsonType, body: `{"name": "x"`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: malformed JSON"}`},
		{name: "an empty body", contentType: jsonType, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: must be a JSON object"}`},
		{name: "an array", contentType: jsonType, body: `[]`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: must be a JSON object"}`},
		{name: "two objects", contentType: jsonType, body: `{} {}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: must hold one JSON object"}`},
		{name: "a string for an integer", contentType: jsonType, body: `{"count": "two"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"count: must be an integer"}`},
		{name: "a fraction for an integer", contentType: jsonType, body: `{"count": 1.5}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"count: must be an integer"}`},
		{name: "a nested field by index", contentType: jsonType, body: `{"items": [{}, {"kind": 3}]}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"items[1].kind: must be a string"}`},
		{name: "over the server's cap", contentType: jsonType, body: `{"name": "` + strings.Repeat("x", 64) + `"}`, limit: 32,
			wantStatus: http.StatusRequestEntityTooLarge, wantBody: `{"error":"too_large"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(test.body))
			if test.contentType != "" {
				r.Header.Set("Content-Type", test.contentType)
			}
			var decoded bool
			w, log := respond(t, r, func(o httpjson.Responder, w http.ResponseWriter, r *http.Request) {
				if test.limit > 0 {
					r.Body = http.MaxBytesReader(w, r.Body, test.limit)
				}
				var in input
				decoded = o.Decode(w, r, &in)
			})
			if test.wantStatus == 0 {
				if !decoded {
					t.Fatalf("Decode() = false, answered %d %s", w.Code, w.Body.String())
				}
				return
			}
			if got := strings.TrimSpace(w.Body.String()); decoded || w.Code != test.wantStatus ||
				(test.wantBody != "" && got != test.wantBody) {
				t.Fatalf("Decode() = %t, answered %d %s; want false, %d %s", decoded, w.Code, got, test.wantStatus, test.wantBody)
			}
			if strings.Contains(log, "xxxx") {
				t.Errorf("log holds the body:\n%s", log)
			}
		})
	}
}

func TestError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
		wantLogged bool
	}{
		{name: "not found", err: fmt.Errorf("read vehicle 3: %w", store.ErrNotFound), wantStatus: http.StatusNotFound,
			wantBody: `{"error":"not_found"}`},
		{name: "read-only", err: store.ErrReadOnly, wantStatus: http.StatusConflict,
			wantBody: `{"error":"read_only","detail":"imported records change only through their importer"}`},
		{name: "a refused value", err: &check.Error{Field: "vin", Problem: "another vehicle has it"},
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"vin: another vehicle has it"}`},
		{name: "an outage", err: fmt.Errorf("list vehicles: %w", context.DeadlineExceeded),
			wantStatus: http.StatusServiceUnavailable, wantBody: `{"error":"unavailable"}`, wantLogged: true},
		{name: "a fault", err: errors.New("scan vehicle: unexpected type"), wantStatus: http.StatusInternalServerError,
			wantBody: `{"error":"internal_error"}`, wantLogged: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/vehicles/3", nil)
			w, log := respond(t, r, func(o httpjson.Responder, w http.ResponseWriter, r *http.Request) { o.Error(w, r, test.err) })
			if got := strings.TrimSpace(w.Body.String()); w.Code != test.wantStatus || got != test.wantBody {
				t.Fatalf("Error() answered %d %s, want %d %s", w.Code, got, test.wantStatus, test.wantBody)
			}
			if logged := strings.Contains(log, "api request failed"); logged != test.wantLogged {
				t.Errorf("logged failure = %t, want %t:\n%s", logged, test.wantLogged, log)
			}
		})
	}
}

// TestJSONThatCannotEncode checks that a body Go can't encode, a
// programming error, still gets the client an answer.
func TestJSONThatCannotEncode(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	w, log := respond(t, r, func(o httpjson.Responder, w http.ResponseWriter, r *http.Request) {
		o.JSON(w, r, http.StatusOK, map[string]any{"f": func() {}})
	})
	if w.Code != http.StatusInternalServerError || !strings.Contains(log, "api request failed") {
		t.Fatalf("JSON() of a func answered %d and logged %q, want 500 and a logged failure", w.Code, log)
	}
}

func TestParseID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		text string
		want int64 // 0 when the text is refused
	}{
		{"1", 1}, {"12", 12}, {"9223372036854775807", 9223372036854775807},
		{"0", 0}, {"-1", 0}, {"+1", 0}, {"01", 0}, {"1.0", 0}, {"", 0}, {"twelve", 0}, {" 1", 0},
		{"9223372036854775808", 0},
	}
	for _, test := range tests {
		got, ok := httpjson.ParseID(test.text)
		if ok != (test.want != 0) || got != test.want {
			t.Errorf("ParseID(%q) = %d, %t; want %d, %t", test.text, got, ok, test.want, test.want != 0)
		}
	}
}
