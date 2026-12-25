package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

type panicReader struct{}

func (panicReader) Read([]byte) (int, error) {
	panic("private panic value")
}

func TestHandlerPanic(t *testing.T) {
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
	h := New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	body := io.MultiReader(strings.NewReader(`{"display_name":"private body"}`), panicReader{})
	req := httptest.NewRequestWithContext(ctx, "PUT", fleetPath+"/"+carID, body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("If-Match", `"private version"`)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	w.Header().Set("Set-Cookie", "private cookie")
	w.Header().Set("Content-Length", "999")
	w.Header().Set("Content-Encoding", "gzip")
	h.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError || w.Body.String() != "{\"error\":\"Internal Server Error\"}\n" {
		t.Fatal("expected a generic 500 response")
	}
	if w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "no-store" ||
		w.Header().Get("Set-Cookie") != "" || w.Header().Get("Content-Length") != "" || w.Header().Get("Content-Encoding") != "" {
		t.Fatal("panic response retained staged headers")
	}
	var event struct {
		Route           string   `json:"route"`
		RequestID       string   `json:"request_id"`
		Status          int      `json:"status"`
		ResponseStarted bool     `json:"response_started"`
		Stack           []string `json:"stack"`
	}
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.Route != "PUT /api/v1/vehicles/{id}" ||
		event.RequestID == "" || event.RequestID != w.Header().Get("X-Request-ID") ||
		event.Status != 500 || event.ResponseStarted || !strings.Contains(strings.Join(event.Stack, "\n"), "panicReader.Read (recovery_test.go:") {
		t.Fatal("missing registered route, status or panic call site")
	}
	for _, secret := range []string{carID, "private", token, "0x"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("panic log included a request value, panic value or raw stack argument")
		}
	}
}

func TestPanicAfterResponseStart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		start func(http.ResponseWriter) error
		want  int
	}{
		{"headers", func(w http.ResponseWriter) error {
			w.WriteHeader(http.StatusPartialContent)
			return nil
		}, 206},
		{"body", func(w http.ResponseWriter) error {
			_, err := io.WriteString(w, "partial")
			return err
		}, 200},
		{"flush", func(w http.ResponseWriter) error {
			return http.NewResponseController(w).Flush()
		}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			s := server{log: slog.New(slog.NewJSONHandler(&logs, nil))}
			h := s.serveRoute(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if err := tc.start(w); err != nil {
					t.Error(err)
				}
				panic("private")
			}))
			rec := httptest.NewRecorder()
			defer func() {
				if err, ok := recover().(error); !ok || !errors.Is(err, http.ErrAbortHandler) || rec.Code != tc.want || strings.Contains(rec.Body.String(), "error") {
					t.Error("expected an abort without a second response")
				}
				if !strings.Contains(logs.String(), `"response_started":true`) || strings.Contains(logs.String(), "private") {
					t.Error("expected a redacted partial response diagnostic")
				}
			}()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/", nil))
		})
	}
}

func TestPanicInterruptsDownload(t *testing.T) {
	t.Parallel()
	s := server{log: slog.New(slog.DiscardHandler)}
	ts := httptest.NewServer(s.serveRoute(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1024")
		if _, err := io.WriteString(w, "partial"); err != nil {
			t.Error(err)
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
		}
		panic("private")
	})))
	defer ts.Close()
	client := ts.Client()
	client.Timeout = 5 * time.Second
	req, err := http.NewRequestWithContext(t.Context(), "GET", ts.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(res.Body)
	if closeErr := res.Body.Close(); closeErr != nil {
		t.Error(closeErr)
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) || string(data) != "partial" {
		t.Fatalf("expected an incomplete transfer, got %d bytes and %v", len(data), err)
	}
}

func TestDeliberateAbort(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	s := server{log: slog.New(slog.NewJSONHandler(&logs, nil))}
	h := s.serveRoute(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	rec := httptest.NewRecorder()
	defer func() {
		if err, ok := recover().(error); !ok || !errors.Is(err, http.ErrAbortHandler) || rec.Body.Len() != 0 || logs.Len() != 0 {
			t.Error("deliberate HTTP abort was handled as a panic")
		}
	}()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/", nil))
}
