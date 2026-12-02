package readings_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/api/readings"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/reading"
)

// storeCall is one method call that stubStore saw.
type storeCall struct {
	Method string
	Actor  int64
	File   files.Digest
	Input  reading.Fields
}

// stubStore answers with its readings, or fails every call with err. A
// create returns its first reading.
type stubStore struct {
	readings []reading.Reading
	err      error
	calls    *[]storeCall
}

func (s stubStore) Readings(_ context.Context, d files.Digest) ([]reading.Reading, error) {
	*s.calls = append(*s.calls, storeCall{Method: "Readings", File: d})
	return s.readings, s.err
}

func (s stubStore) CreateReading(_ context.Context, actor int64, d files.Digest, f reading.Fields) (
	reading.Reading, error) {
	*s.calls = append(*s.calls, storeCall{Method: "CreateReading", Actor: actor, File: d, Input: f})
	if s.err != nil {
		return reading.Reading{}, s.err
	}
	return s.readings[0], nil
}

// stored commits content to a new file store, closed when the test ends,
// and returns the store and the file's digest.
func stored(t *testing.T, content string) (*files.Store, files.Digest) {
	t.Helper()
	fileStore, err := files.Open(t.TempDir())
	if err != nil {
		t.Fatalf("files.Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := fileStore.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	w, err := fileStore.Create(int64(len(content)))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatalf("Write() error = %v", errors.Join(err, w.Close()))
	}
	d, err := w.Commit()
	if err := errors.Join(err, w.Close()); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	return fileStore, d
}

func TestReadingRoutes(t *testing.T) {
	t.Parallel()
	fileStore, scan := stored(t, "%PDF-1.4 synthetic scan")
	never := files.Digest(sha256.Sum256([]byte("never stored")))
	example := reading.Reading{ID: 3, FileSHA256: scan, Fields: reading.Fields{Reader: "example-model",
		Result: json.RawMessage(`{"invoice_number":"1001"}`)}, CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	exampleJSON := `{"id":3,"file_sha256":"` + scan.String() + `","reader":"example-model","prompt":"",` +
		`"result":{"invoice_number":"1001"},"created_at":"2026-01-02T03:04:05Z"}`
	path := "/api/v1/files/" + scan.String() + "/readings"
	tests := []struct {
		name, method, path, body string
		files                    *files.Store
		err                      error
		status                   int
		want                     string
		calls                    []storeCall
	}{
		{name: "list", method: http.MethodGet, path: path, files: fileStore, status: http.StatusOK,
			want: `{"readings":[` + exampleJSON + `]}`, calls: []storeCall{{Method: "Readings", File: scan}}},
		{name: "list without a file store", method: http.MethodGet, path: path, status: http.StatusOK,
			calls: []storeCall{{Method: "Readings", File: scan}}},
		{name: "list a malformed digest", method: http.MethodGet, path: "/api/v1/files/ABC/readings",
			files: fileStore, status: http.StatusNotFound, calls: []storeCall{}},
		{name: "create", method: http.MethodPost, path: path, files: fileStore,
			body:   `{"reader": "example-model", "prompt": "Draft it.", "result": {"invoice_number": "1001"}}`,
			status: http.StatusCreated, want: exampleJSON,
			calls: []storeCall{{Method: "CreateReading", Actor: 7, File: scan, Input: reading.Fields{
				Reader: "example-model", Prompt: "Draft it.", Result: json.RawMessage(`{"invoice_number": "1001"}`)}}}},
		{name: "create for a file never stored", method: http.MethodPost, files: fileStore,
			path: "/api/v1/files/" + never.String() + "/readings", body: `{"reader": "m", "result": {}}`,
			status: http.StatusNotFound, want: `{"error":"not_found"}`, calls: []storeCall{}},
		{name: "create refused by the store", method: http.MethodPost, path: path, files: fileStore,
			err: &check.Error{Field: "reader", Problem: "is required"}, body: `{"result": {}}`,
			status: http.StatusBadRequest, want: `{"error":"invalid_request","detail":"reader: is required"}`},
		{name: "create with a server-owned key", method: http.MethodPost, path: path, files: fileStore,
			body: `{"reader": "m", "result": {}, "id": 9}`, status: http.StatusBadRequest,
			want: `{"error":"invalid_request","detail":"body: unknown field \"id\""}`, calls: []storeCall{}},
		// A result's keys are the document's data, so a refusal never names
		// one.
		{name: "create with a repeated key in the result", method: http.MethodPost, path: path, files: fileStore,
			body: `{"reader": "m", "result": {"s3cr3t": 1, "s3cr3t": 2}}`, status: http.StatusBadRequest,
			want: `{"error":"invalid_request","detail":"result: holds a repeated key"}`, calls: []storeCall{}},
		{name: "create without a file store", method: http.MethodPost, path: path, body: `{"reader": "m", "result": {}}`,
			status: http.StatusNotImplemented, want: `{"error":"no_file_store","detail":"this server keeps no files"}`,
			calls: []storeCall{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			calls := []storeCall{}
			s := stubStore{readings: []reading.Reading{example}, err: test.err, calls: &calls}
			mux := http.NewServeMux()
			for pattern, route := range readings.Routes(s, test.files, httpjson.NewResponder(slog.New(slog.DiscardHandler))) {
				mux.HandleFunc(pattern, route)
			}
			ctx := account.NewContext(t.Context(), account.Principal{UserID: 7})
			r := httptest.NewRequestWithContext(ctx, test.method, test.path, strings.NewReader(test.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			got := strings.TrimSpace(w.Body.String())
			if w.Code != test.status || (test.want != "" && got != test.want) {
				t.Fatalf("%s %s = %d %s, want %d %s", test.method, test.path, w.Code, got, test.status, test.want)
			}
			if test.calls != nil && !reflect.DeepEqual(calls, test.calls) {
				t.Errorf("store calls = %+v\nwant %+v", calls, test.calls)
			}
		})
	}
}
