package httpjson_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/store"
)

// input is a synthetic route input with the shapes that decoding errors
// name: a string, an integer, a time, a list of objects holding a value
// type with its own rules, and free-form details and result.
type input struct {
	Name  string    `json:"name"`
	Count int       `json:"count"`
	At    time.Time `json:"at"`
	Items []struct {
		Kind string `json:"kind"`
		When when   `json:"when"`
	} `json:"items"`
	Details json.RawMessage `json:"details"`
	Result  json.RawMessage `json:"result"`
}

// when stands in for a value type such as a date: it accepts only "ok", and
// refuses anything else the way such a type does, with a *check.Error that
// names no field and doesn't repeat the value.
type when string

func (v *when) UnmarshalJSON(b []byte) error {
	if string(b) != `"ok"` {
		return &check.Error{Problem: "must be a date as YYYY-MM-DD"}
	}
	*v = "ok"
	return nil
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
		{name: "a value type of its own", contentType: jsonType, body: `{"items": [{"when": "ok"}]}`},
		{name: "a key in another case", contentType: jsonType, body: `{"NAME": "s3cr3t"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: unknown field \"NAME\""}`},
		{name: "a repeated key", contentType: jsonType, body: `{"name": "s3cr3t", "name": "s3cr3t"}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"name: is repeated"}`},
		{name: "a repeated key inside", contentType: jsonType, body: `{"items": [{"kind": "s3cr3t", "kind": "s3cr3t"}]}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"items[0].kind: is repeated"}`},
		{name: "invalid UTF-8", contentType: jsonType, body: "{\"name\": \"s3cr3t\xff\"}", wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: malformed JSON"}`},
		{name: "an unpaired surrogate", contentType: jsonType, body: `{"name": "s3cr3t\ud800"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: malformed JSON"}`},
		{name: "null", contentType: jsonType, body: `null`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: must be a JSON object"}`},
		{name: "an unknown key inside", contentType: jsonType, body: `{"items": [{"bogus": "s3cr3t"}]}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"items[0]: unknown field \"bogus\""}`},
		{name: "junk after the object", contentType: jsonType, body: `{} s3cr3t`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: malformed JSON"}`},
		{name: "a value its type refuses", contentType: jsonType, body: `{"items": [{}, {"when": "s3cr3t"}]}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"items[1].when: must be a date as YYYY-MM-DD"}`},
		{name: "a time it can't read", contentType: jsonType, body: `{"at": "s3cr3t"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"at: is not valid"}`},
		{name: "cut off inside a value", contentType: jsonType, body: `{"items": [{"kind": "` + strings.Repeat("x", 64) + `"}]}`,
			limit: 24, wantStatus: http.StatusRequestEntityTooLarge, wantBody: `{"error":"too_large"}`},
		// Keys inside details are the client's data, so a refusal never names
		// them, and a key that looks like an index never reads as one.
		{name: "a repeated key in details", contentType: jsonType, body: `{"details": {"s3cr3t": 1, "s3cr3t": 2}}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"details: holds a repeated key"}`},
		{name: "a repeated key deep in details", contentType: jsonType,
			body: `{"details": {"jobs": [{"s3cr3t": 1}, {"s3cr3t": 1, "s3cr3t": 2}]}}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"details: holds a repeated key"}`},
		{name: "a repeated key in details like an index", contentType: jsonType, body: `{"details": {"0": 1, "0": 2}}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"details: holds a repeated key"}`},
		{name: "details repeated", contentType: jsonType, body: `{"details": {}, "details": {}}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"details: is repeated"}`},
		// A reading's result is free-form too.
		{name: "a repeated key in a result", contentType: jsonType,
			body:       `{"result": {"pages": [{"s3cr3t": 1, "s3cr3t": 2}]}}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"result: holds a repeated key"}`},
		{name: "result repeated", contentType: jsonType, body: `{"result": {}, "result": {}}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"result: is repeated"}`},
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
			// A refusal never repeats a value the client sent, or a key inside
			// details or result, in the response or the log. It may name other
			// keys, such as an unknown one.
			for _, out := range []string{w.Body.String(), log} {
				if strings.Contains(out, "xxxx") || strings.Contains(out, "s3cr3t") {
					t.Errorf("a refusal repeats the body:\n%s", out)
				}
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
