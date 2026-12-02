package attachments_test

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/attachments"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/store"
)

// pngSignature is the first bytes of every PNG file, which is all that
// sniffing reads to name one.
const pngSignature = "\x89PNG\r\n\x1a\n"

// scan is a synthetic file that sniffs as a PNG.
var scan = []byte(pngSignature + "a synthetic scan")

// storeCall is one method call that stubStore saw.
type storeCall struct {
	Method    string
	Actor     int64
	ID        int64
	OwnerType attachment.OwnerType
	Input     attachment.Fields
	File      attachment.File
}

// stubStore answers with its attachments, or fails every call with err. A
// method that finds no attachment with the requested ID returns
// store.ErrNotFound, and a create returns the first attachment.
type stubStore struct {
	attachments []attachment.Attachment
	err         error
	calls       *[]storeCall
}

func (s stubStore) Attachments(_ context.Context, ownerType attachment.OwnerType, ownerID int64) (
	[]attachment.Attachment, error) {
	s.note(storeCall{Method: "Attachments", OwnerType: ownerType, ID: ownerID})
	return s.attachments, s.err
}

func (s stubStore) Attachment(_ context.Context, id int64) (attachment.Attachment, error) {
	s.note(storeCall{Method: "Attachment", ID: id})
	return s.find(id)
}

func (s stubStore) CreateAttachment(_ context.Context, actor int64, f attachment.Fields, file attachment.File) (
	attachment.Attachment, error) {
	s.note(storeCall{Method: "CreateAttachment", Actor: actor, Input: f, File: file})
	if s.err != nil || len(s.attachments) == 0 {
		return attachment.Attachment{}, cmp.Or(s.err, errors.New("stubStore has no attachment to return"))
	}
	return s.attachments[0], nil
}

func (s stubStore) ReplaceAttachment(_ context.Context, actor, id int64, f attachment.Fields, file attachment.File) (
	attachment.Attachment, error) {
	s.note(storeCall{Method: "ReplaceAttachment", Actor: actor, ID: id, Input: f, File: file})
	return s.find(id)
}

func (s stubStore) DeleteAttachment(_ context.Context, actor, id int64) error {
	s.note(storeCall{Method: "DeleteAttachment", Actor: actor, ID: id})
	_, err := s.find(id)
	return err
}

func (s stubStore) find(id int64) (attachment.Attachment, error) {
	if s.err != nil {
		return attachment.Attachment{}, s.err
	}
	for _, a := range s.attachments {
		if a.ID == id {
			return a, nil
		}
	}
	return attachment.Attachment{}, store.ErrNotFound
}

func (s stubStore) note(c storeCall) {
	if s.calls != nil {
		*s.calls = append(*s.calls, c)
	}
}

// openStore opens a file store in a new directory, closed when the test
// ends, and returns it and its directory.
func openStore(t *testing.T) (*files.Store, string) {
	t.Helper()
	dir := t.TempDir()
	fileStore, err := files.Open(dir)
	if err != nil {
		t.Fatalf("files.Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := fileStore.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return fileStore, dir
}

// serve sends one request to the routes as user 7, as the server would
// after authenticating it, and returns the response.
func serve(t *testing.T, s attachments.Store, fileStore *files.Store, method, path string, body io.Reader,
	headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, route := range attachments.Routes(s, fileStore, httpjson.NewResponder(slog.New(slog.DiscardHandler))) {
		mux.HandleFunc(pattern, route)
	}
	ctx := account.NewContext(t.Context(), account.Principal{UserID: 7})
	r := httptest.NewRequestWithContext(ctx, method, path, body)
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

// upload stores content through the upload route and returns the response.
func upload(t *testing.T, fileStore *files.Store, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	return serve(t, stubStore{}, fileStore, http.MethodPost, "/api/v1/files", bytes.NewReader(content))
}

// zeros reads as an endless run of zero bytes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestUpload(t *testing.T) {
	t.Parallel()
	fileStore, dir := openStore(t)
	digest := files.Digest(sha256.Sum256(scan))
	want := `{"file_sha256":"` + digest.String() + `","content_type":"image/png","byte_size":24}`

	w := upload(t, fileStore, scan)
	if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusCreated || got != want {
		t.Fatalf("first upload = %d %s, want 201 %s", w.Code, got, want)
	}
	if got := w.Header().Get("Location"); got != "/api/v1/files/"+digest.String() {
		t.Errorf("Location = %q, want the stored file's route", got)
	}
	// The same bytes again are the same file, which the store already holds.
	w = upload(t, fileStore, scan)
	if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusOK || got != want {
		t.Fatalf("second upload = %d %s, want 200 %s", w.Code, got, want)
	}
	stored, err := fs.ReadFile(os.DirFS(dir), "sha256/"+digest.String())
	if err != nil || !bytes.Equal(stored, scan) {
		t.Fatalf("stored file = %q, %v; want the uploaded bytes", stored, err)
	}

	refusals := []struct {
		name   string
		body   io.Reader
		status int
		want   string
	}{
		{name: "text", body: strings.NewReader("plain text, not a scan"), status: http.StatusUnsupportedMediaType,
			want: `{"error":"unsupported_media_type","detail":"body: must be a PDF, JPEG, or PNG file"}`},
		{name: "nothing", body: strings.NewReader(""), status: http.StatusUnsupportedMediaType,
			want: `{"error":"unsupported_media_type","detail":"body: must be a PDF, JPEG, or PNG file"}`},
		{name: "a file past the limit",
			body:   io.MultiReader(strings.NewReader(pngSignature), io.LimitReader(zeros{}, attachment.MaxBytes)),
			status: http.StatusRequestEntityTooLarge, want: `{"error":"too_large"}`},
	}
	for _, test := range refusals {
		w := serve(t, stubStore{}, fileStore, http.MethodPost, "/api/v1/files", test.body)
		if got := strings.TrimSpace(w.Body.String()); w.Code != test.status || got != test.want {
			t.Errorf("upload of %s = %d %s, want %d %s", test.name, w.Code, got, test.status, test.want)
		}
	}
	// Only the one file was stored, and no refusal left a partial file.
	for sub, want := range map[string]int{"sha256": 1, "tmp": 0} {
		if entries, err := os.ReadDir(filepath.Join(dir, sub)); err != nil || len(entries) != want {
			t.Errorf("%s/ holds %d entries, %v; want %d", sub, len(entries), err, want)
		}
	}
}

func TestDownload(t *testing.T) {
	t.Parallel()
	fileStore, _ := openStore(t)
	digest := files.Digest(sha256.Sum256(scan))
	if w := upload(t, fileStore, scan); w.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", w.Code, w.Body.String())
	}
	w := serve(t, stubStore{}, fileStore, http.MethodGet, "/api/v1/files/"+digest.String(), nil)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), scan) {
		t.Fatalf("download = %d %q, want 200 and the stored bytes", w.Code, w.Body.Bytes())
	}
	for header, want := range map[string]string{"Content-Type": "image/png", "ETag": `"` + digest.String() + `"`} {
		if got := w.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	// A client can ask for part of a file, as a viewer paging through a
	// large scan does.
	w = serve(t, stubStore{}, fileStore, http.MethodGet, "/api/v1/files/"+digest.String(), nil, "Range", "bytes=0-3")
	if w.Code != http.StatusPartialContent || w.Body.String() != pngSignature[:4] {
		t.Errorf("ranged download = %d %q, want 206 and the first 4 bytes", w.Code, w.Body.String())
	}

	// A stored file that can't be attached, as a document's OCR text, goes
	// out as plain bytes.
	text := commit(t, fileStore, []byte("OCR text"))
	w = serve(t, stubStore{}, fileStore, http.MethodGet, "/api/v1/files/"+text.String(), nil)
	if got := w.Header().Get("Content-Type"); w.Code != http.StatusOK || got != "application/octet-stream" {
		t.Errorf("download of text = %d with type %q, want 200 application/octet-stream", w.Code, got)
	}

	for _, path := range []string{
		"/api/v1/files/" + files.Digest(sha256.Sum256([]byte("never stored"))).String(),
		"/api/v1/files/" + strings.ToUpper(digest.String()),
		"/api/v1/files/not-a-digest",
	} {
		if w := serve(t, stubStore{}, fileStore, http.MethodGet, path, nil); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, w.Code)
		}
	}
}

// commit stores content in fileStore directly, as intake stores a
// document's text, and returns its digest.
func commit(t *testing.T, fileStore *files.Store, content []byte) files.Digest {
	t.Helper()
	w, err := fileStore.Create(int64(len(content)))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatalf("Write() error = %v", errors.Join(err, w.Close()))
	}
	d, err := w.Commit()
	if err := errors.Join(err, w.Close()); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	return d
}

// exampleAttachment is the synthetic attachment the stub store holds. The
// store hands back times in UTC, so the fixture's are too.
var exampleAttachment = attachment.Attachment{ID: 4,
	Fields: attachment.Fields{OwnerType: attachment.OwnerWorkRecord, OwnerID: 12,
		FileSHA256: files.Digest(sha256.Sum256(scan)), Title: "Repair order 1234"},
	File:      attachment.File{ContentType: document.PNG, ByteSize: int64(len(scan))},
	CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), UpdatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}

func TestAttachmentRoutes(t *testing.T) {
	t.Parallel()
	fileStore, _ := openStore(t)
	if w := upload(t, fileStore, scan); w.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", w.Code, w.Body.String())
	}
	text := commit(t, fileStore, []byte("OCR text"))
	body := func(digest string) string {
		return `{"owner_type": "work_records", "owner_id": 12, "file_sha256": "` + digest +
			`", "title": "  Repair order 1234  ", "notes": "", "paperless_id": null}`
	}
	good := body(exampleAttachment.FileSHA256.String())
	asJSON := []string{"Content-Type", "application/json"}
	measured := attachment.File{ContentType: document.PNG, ByteSize: int64(len(scan))}
	stated := exampleAttachment.Fields
	tests := []struct {
		name, method, path, body string
		status                   int
		// want is the whole body, or empty to check only the status.
		want string
		// call is what the store must have been asked, if anything.
		call *storeCall
	}{
		{name: "create", method: http.MethodPost, path: "/api/v1/attachments", body: good, status: http.StatusCreated,
			call: &storeCall{Method: "CreateAttachment", Actor: 7, Input: stated, File: measured}},
		{name: "replace", method: http.MethodPut, path: "/api/v1/attachments/4", body: good, status: http.StatusOK,
			call: &storeCall{Method: "ReplaceAttachment", Actor: 7, ID: 4, Input: stated, File: measured}},
		{name: "a file never uploaded", method: http.MethodPost, path: "/api/v1/attachments",
			body:   body(files.Digest(sha256.Sum256([]byte("never stored"))).String()),
			status: http.StatusBadRequest,
			want:   `{"error":"invalid_request","detail":"file_sha256: names no stored file; upload it first"}`},
		{name: "a file that can't be attached", method: http.MethodPost, path: "/api/v1/attachments",
			body: body(text.String()), status: http.StatusBadRequest,
			want: `{"error":"invalid_request","detail":"file_sha256: names a file that is not a PDF, JPEG, or PNG"}`},
		{name: "no file", method: http.MethodPost, path: "/api/v1/attachments",
			body: `{"owner_type": "vehicles", "owner_id": 1}`, status: http.StatusBadRequest,
			want: `{"error":"invalid_request","detail":"file_sha256: is required"}`},
		{name: "a server-owned key", method: http.MethodPost, path: "/api/v1/attachments",
			body: `{"owner_type": "vehicles", "owner_id": 1, "byte_size": 9}`, status: http.StatusBadRequest,
			want: `{"error":"invalid_request","detail":"body: unknown field \"byte_size\""}`},
		{name: "list all", method: http.MethodGet, path: "/api/v1/attachments", status: http.StatusOK,
			call: &storeCall{Method: "Attachments"}},
		{name: "list one record's", method: http.MethodGet, path: "/api/v1/attachments?owner_type=vehicles&owner_id=3",
			status: http.StatusOK, call: &storeCall{Method: "Attachments", OwnerType: attachment.OwnerVehicle, ID: 3}},
		{name: "list without the owner's type", method: http.MethodGet, path: "/api/v1/attachments?owner_id=3",
			status: http.StatusBadRequest,
			want:   `{"error":"invalid_request","detail":"owner_type: must be one of vehicles, work_records, registrations"}`},
		{name: "list without the owner's ID", method: http.MethodGet, path: "/api/v1/attachments?owner_type=vehicles",
			status: http.StatusBadRequest, want: `{"error":"invalid_request","detail":"owner_id: must be a positive integer"}`},
		{name: "get", method: http.MethodGet, path: "/api/v1/attachments/4", status: http.StatusOK,
			call: &storeCall{Method: "Attachment", ID: 4}},
		{name: "get a missing one", method: http.MethodGet, path: "/api/v1/attachments/5", status: http.StatusNotFound,
			want: `{"error":"not_found"}`, call: &storeCall{Method: "Attachment", ID: 5}},
		{name: "delete", method: http.MethodDelete, path: "/api/v1/attachments/4", status: http.StatusNoContent,
			call: &storeCall{Method: "DeleteAttachment", Actor: 7, ID: 4}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var calls []storeCall
			s := stubStore{attachments: []attachment.Attachment{exampleAttachment}, calls: &calls}
			w := serve(t, s, fileStore, test.method, test.path, strings.NewReader(test.body), asJSON...)
			got := strings.TrimSpace(w.Body.String())
			if w.Code != test.status || (test.want != "" && got != test.want) {
				t.Fatalf("%s %s = %d %s, want %d %s", test.method, test.path, w.Code, got, test.status, test.want)
			}
			if test.call != nil && (len(calls) != 1 || !reflect.DeepEqual(calls[0], *test.call)) {
				t.Errorf("store calls = %+v, want one %+v", calls, *test.call)
			}
			if test.call == nil && len(calls) != 0 {
				t.Errorf("store calls = %+v, want none", calls)
			}
		})
	}
}

// TestAttachmentJSON checks an attachment's wire format, which change
// events also record.
func TestAttachmentJSON(t *testing.T) {
	t.Parallel()
	got, err := json.Marshal(exampleAttachment)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	want := `{"id":4,"owner_type":"work_records","owner_id":12,"file_sha256":"` + exampleAttachment.FileSHA256.String() +
		`","title":"Repair order 1234","notes":"","paperless_id":null,"content_type":"image/png","byte_size":24,` +
		`"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05Z"}`
	if string(got) != want {
		t.Fatalf("JSON = %s\nwant %s", got, want)
	}
}

// TestWithoutAFileStore checks that a server keeping no files refuses only
// the routes that need them.
func TestWithoutAFileStore(t *testing.T) {
	t.Parallel()
	s := stubStore{attachments: []attachment.Attachment{exampleAttachment}}
	want := `{"error":"no_file_store","detail":"this server keeps no files"}`
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/files"},
		{http.MethodGet, "/api/v1/files/" + exampleAttachment.FileSHA256.String()},
		{http.MethodPost, "/api/v1/attachments"},
		{http.MethodPut, "/api/v1/attachments/4"},
	} {
		w := serve(t, s, nil, route.method, route.path, bytes.NewReader(scan), "Content-Type", "application/json")
		if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusNotImplemented || got != want {
			t.Errorf("%s %s = %d %s, want 501 %s", route.method, route.path, w.Code, got, want)
		}
	}
	for _, route := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/api/v1/attachments", http.StatusOK},
		{http.MethodGet, "/api/v1/attachments/4", http.StatusOK},
		{http.MethodDelete, "/api/v1/attachments/4", http.StatusNoContent},
	} {
		if w := serve(t, s, nil, route.method, route.path, nil); w.Code != route.status {
			t.Errorf("%s %s = %d, want %d", route.method, route.path, w.Code, route.status)
		}
	}
}
