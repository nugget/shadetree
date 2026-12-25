package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/store"
)

const (
	mediaPath      = "/api/v1/media"
	attachmentPath = "/api/v1/media-attachments"
	attachmentList = fleetPath + "/" + carID + "/media-attachments"
)

// A fresh multipart boundary on every attempt must not change retry identity.
func multipartBody(t *testing.T, fields ...string) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if len(fields)%2 != 0 {
		t.Fatal("expected form name/value pairs")
	}
	for len(fields) >= 2 {
		name, value := fields[0], fields[1]
		fields = fields[2:]
		if name == "file" {
			f, err := form.CreateFormFile("file", "private.bin")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(f, value); err != nil {
				t.Fatal(err)
			}
		} else if err := form.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, form.FormDataContentType()
}

func sendFile(t *testing.T, h http.Handler, status int, token, key string, fields ...string) string {
	t.Helper()
	body, contentType := multipartBody(t, fields...)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, mediaPath, body)
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Idempotency-Key", key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != status || strings.Contains(rec.Body.String(), "private") {
		t.Fatalf("upload returned %d, want %d with no private data", rec.Code, status)
	}
	if status != 201 {
		return ""
	}
	var receipt recordReceipt
	if err := json.Unmarshal(rec.Body.Bytes(), &receipt); err != nil || !receipt.ID.Valid ||
		rec.Header().Get("Location") != mediaPath+"/"+receipt.ID.String() {
		t.Fatal("invalid upload receipt")
	}
	return receipt.ID.String()
}

func TestMediaAPI(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := historyFixture(t)
	const data = "private\x00\xff\r\n=1\n"
	upload := func(status int, content, source string) string {
		t.Helper()
		return sendFile(t, h, status, tech, testKey, "file", content, "source", source, "content_type", "text/html")
	}
	id := upload(201, data, "camera")
	path := mediaPath + "/" + id
	get := request(t, h, 200, "GET", path, editor, "", "")
	var info store.Original
	if err := json.Unmarshal(get.Body.Bytes(), &info); err != nil || info.ContentType != "text/html" ||
		info.OriginalFilename == nil || *info.OriginalFilename != "private.bin" || info.Source == nil || *info.Source != "camera" ||
		info.ByteSize != len(data) || info.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) || bytes.Contains(get.Body.Bytes(), []byte(`"content":`)) {
		t.Fatalf("incorrect file metadata: %v", err)
	}
	tag := get.Header().Get("ETag")
	const edit = `{"content_type":"image/jpeg","source_reference":"example"}`
	request(t, h, 428, "PUT", path, editor, "", edit)
	request(t, h, 400, "PUT", path, editor, tag, get.Body.String())
	request(t, h, 422, "PUT", path, editor, tag, `{"content_type":"*/*"}`)
	request(t, h, 204, "PUT", path, editor, tag, edit)
	request(t, h, 412, "PUT", path, tech, tag, edit)
	if upload(201, data, "camera") != id {
		t.Fatal("retry lost the original ID after correction")
	}
	upload(409, data+"x", "camera")
	upload(409, data, "scanner")
	current := request(t, h, 200, "GET", path, tech, "", "")
	if !strings.Contains(current.Body.String(), `"source_reference":"example"`) || strings.Contains(current.Body.String(), "private") {
		t.Fatal("retry undid a metadata correction")
	}
	download := request(t, h, 200, "GET", path+"/content", editor, "", "")
	if download.Body.String() != data || download.Header().Get("Content-Type") != "application/octet-stream" ||
		download.Header().Get("Content-Disposition") != "attachment" || download.Header().Get("Content-Length") != strconv.Itoa(len(data)) ||
		download.Header().Get("Cache-Control") != "no-store" || download.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("download changed bytes or trusted supplied metadata")
	}
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT m.added_by=t.id AND m.changed_by=e.id FROM media m,users t,users e
        WHERE m.id=$1 AND t.username='tech' AND e.username='editor'`, id).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("wrong media attribution: %v", err)
	}
	empty := sendFile(t, h, 201, tech, nextKey, "file", "")
	if request(t, h, 200, "GET", mediaPath+"/"+empty+"/content", tech, "", "").Body.Len() != 0 {
		t.Fatal("expected empty original")
	}
}

func TestUploadValidation(t *testing.T) {
	t.Parallel()
	h, db, tech, _ := historyFixture(t)
	request(t, h, 415, "POST", mediaPath, tech, testKey, "{}")
	sendFile(t, h, 400, tech, "", "file", "private")
	sendFile(t, h, 400, tech, testKey, "source", "private")
	sendFile(t, h, 400, tech, testKey, "file", "", "file", "private")
	sendFile(t, h, 400, tech, testKey, "file", "", "source", "1", "source", "2")
	sendFile(t, h, 400, tech, testKey, "file", "", "sha256", "private")
	sendFile(t, h, 400, tech, testKey, "file", "", "source", "\xff")
	sendFile(t, h, 422, tech, testKey, "file", "", "content_type", "image/*")
	sendFile(t, h, 422, tech, testKey, "file", "", "source", "private\x00")
	sendFile(t, h, 413, tech, testKey, "source", "x", "original_filename", strings.Repeat("x", maxFields), "file", "")
	var empty bool
	if err := db.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT FROM media) AND NOT EXISTS(SELECT FROM api_writes)`).Scan(&empty); err != nil || !empty {
		t.Fatalf("failed upload left data: %v", err)
	}
	sendFile(t, h, 201, tech, testKey, "file", "private")
}

func TestMediaAuthorization(t *testing.T) {
	t.Parallel()
	h, _, tech, _ := historyFixture(t)
	for _, path := range []string{mediaPath, attachmentPath} {
		request(t, h, 401, "POST", path, "", testKey, "")
		request(t, h, 401, "GET", path+"/"+carID, "", "", "")
		request(t, h, 401, "PUT", path+"/"+carID, "", "", "")
	}
	for _, path := range []string{mediaPath + "/" + carID + "/content", attachmentList} {
		request(t, h, 401, "GET", path, "", "", "")
		request(t, h, 400, "GET", path+"?token=private", tech, "", "")
	}
	request(t, h, 404, "GET", mediaPath+"/"+carID+"/content", tech, "", "")
	request(t, h, 404, "GET", fleetPath+"/"+testKey+"/media-attachments", tech, "", "")
}

func TestAttachmentAPI(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := historyFixture(t)
	id := sendFile(t, h, 201, tech, testKey, "file", "private")
	reading := createdID(t, h, readingPath, tech, fillKey, standalone)
	fill := createdID(t, h, fillPath, tech, nextKey, minimalFill+`,"odometer_reading_id":"`+reading+`"}`)
	input := `{"media_id":"` + id + `",`
	meter := input + `"odometer_reading_id":"` + reading + `","caption":"Meter"}`
	receipt := input + `"fuel_fill_id":"` + fill + `","caption":"Receipt"}`
	profile := input + `"vehicle_id":"` + carID + `"}`
	request(t, h, 400, "POST", attachmentPath, editor, testKey, input+`"service_guide_id":"`+fill+`"}`)
	request(t, h, 422, "POST", attachmentPath, editor, testKey, input+`"caption":"private"}`)
	request(t, h, 422, "POST", attachmentPath, editor, testKey, input+`"vehicle_id":"`+carID+`","fuel_fill_id":"`+fill+`"}`)
	request(t, h, 422, "POST", attachmentPath, editor, testKey, strings.Replace(receipt, fill, otherID, 1))
	request(t, h, 422, "POST", attachmentPath, editor, testKey, strings.Replace(receipt, id, otherID, 1))
	link := createdID(t, h, attachmentPath, editor, testKey, receipt)
	request(t, h, 422, "POST", attachmentPath, editor, fillKey, receipt)
	request(t, h, 409, "POST", attachmentPath, editor, testKey, meter)
	second := createdID(t, h, attachmentPath, editor, fillKey, meter)
	third := createdID(t, h, attachmentPath, editor, nextKey, profile)
	path := attachmentPath + "/" + link
	r := request(t, h, 200, "GET", path, tech, "", "")
	tag := r.Header().Get("ETag")
	if strings.TrimSpace(r.Body.String()) != receipt {
		t.Fatal("attachment did not round-trip")
	}
	for _, invalid := range []string{meter, profile, strings.Replace(receipt, id, carID, 1), strings.Replace(receipt, fill, carID, 1)} {
		request(t, h, 422, "PUT", path, tech, tag, invalid)
	}
	request(t, h, 204, "PUT", path, tech, tag, strings.Replace(receipt, "Receipt", "Pump", 1))
	request(t, h, 412, "PUT", path, editor, tag, receipt)
	if createdID(t, h, attachmentPath, editor, testKey, receipt) != link {
		t.Fatal("retry changed attachment identity")
	}
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT a.added_by=e.id AND a.changed_by=t.id FROM media_attachments a,users t,users e
        WHERE a.id=$1 AND t.username='tech' AND e.username='editor'`, link).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("incorrect caption attribution: %v", err)
	}
	list := func(url string, ids ...string) []store.AttachmentEntry {
		t.Helper()
		resp := request(t, h, 200, "GET", url, editor, "", "")
		var page attachmentsResponse
		if err := json.Unmarshal(resp.Body.Bytes(), &page); err != nil || page.Attachments == nil || len(page.Attachments) != len(ids) || page.NextOffset != nil {
			t.Fatalf("expected %d attachments: %v", len(ids), err)
		}
		for i, a := range page.Attachments {
			if a.ID.String() != ids[i] || a.MediaID.String() != id || a.Original.ByteSize != 7 {
				t.Fatal("attachment history lost order, original or target")
			}
		}
		return page.Attachments
	}
	entries := list(attachmentList, third, second, link)
	receipts := fillPath + "/" + fill + "/media-attachments"
	list(receipts, link)
	list(receipts + "?offset=1")
	if entries[1].Caption != "Meter" || entries[2].Caption != "Pump" {
		t.Fatal("caption correction did not stay local")
	}
	list(attachmentList+"?offset=2", link)
	list(strings.Replace(attachmentList, carID, otherID, 1))
	withdraw := func(query, id string) {
		t.Helper()
		if _, err := db.Exec(t.Context(), query, id); err != nil {
			t.Fatal(err)
		}
	}
	withdraw("UPDATE fuel_fills SET deleted=now() WHERE id=$1", fill)
	request(t, h, 404, "GET", receipts, editor, "", "")
	list(attachmentList, third, second)
	request(t, h, 404, "GET", path, editor, "", "")
	request(t, h, 404, "PUT", path, editor, tag, receipt)
	request(t, h, 422, "POST", attachmentPath, tech, otherID, receipt)
	withdraw("UPDATE media_attachments SET deleted=now() WHERE id=$1", third)
	list(attachmentList, second)
	replacement := createdID(t, h, attachmentPath, tech, carID, profile)
	if replacement == third {
		t.Fatal("reattachment revived the old link")
	}
	list(attachmentList, replacement, second)
	request(t, h, 404, "GET", attachmentPath+"/"+third, editor, "", "")
	withdraw("UPDATE media SET deleted=now() WHERE id=$1", id)
	list(attachmentList)
	request(t, h, 404, "GET", attachmentPath+"/"+second, tech, "", "")
	request(t, h, 404, "GET", mediaPath+"/"+id, tech, "", "")
	request(t, h, 404, "GET", mediaPath+"/"+id+"/content", tech, "", "")
	request(t, h, 422, "POST", attachmentPath, tech, otherID, meter)
	withdraw("UPDATE media SET deleted=NULL WHERE id=$1", id)
	list(attachmentList, replacement, second)
	withdraw("UPDATE vehicles SET deleted=now() WHERE id=$1", carID)
	request(t, h, 404, "GET", attachmentList, tech, "", "")
	request(t, h, 404, "GET", attachmentPath+"/"+second, tech, "", "")
	request(t, h, 422, "POST", attachmentPath, tech, otherID, meter)
	request(t, h, 200, "GET", mediaPath+"/"+id+"/content", tech, "", "")
}

func TestMultipartEnvelope(t *testing.T) {
	t.Parallel()
	h, _, tech, _ := historyFixture(t)
	const typ = "multipart/form-data; boundary=sample"
	const file = "--sample\r\nContent-Disposition: form-data; name=\"file\"\r\n"
	const end = "\r\nprivate\r\n--sample--\r\n"
	for _, tc := range []struct {
		name, contentType, body string
		status                  int
	}{
		{"missing boundary", "multipart/form-data", file + end, 400},
		{"incomplete", typ, file + "\r\nprivate", 400},
		{"encoded", typ, file + "Content-Transfer-Encoding: quoted-printable\r\n" + end, 400},
		{"no file headers", typ, file + end, 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), "POST", mediaPath, strings.NewReader(tc.body))
			r.Header.Set("Authorization", "Bearer "+tech)
			r.Header.Set("Idempotency-Key", testKey)
			r.Header.Set("Content-Type", tc.contentType)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
		})
	}
}

// Generate the large parts on demand so the test client holds no file copy.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestMediaSize(t *testing.T) {
	// Keep the largest allocations out of parallel tests.
	h, db, member, _ := historyFixture(t)
	const limit = 128 << 20
	const prefix = "--sample\r\nContent-Disposition: form-data; name=\"file\"\r\n\r\n"
	const suffix = "\r\n--sample--\r\n"
	t.Run("oversized content length", func(t *testing.T) {
		r := httptest.NewRequestWithContext(t.Context(), "POST", mediaPath, nil)
		r.ContentLength = maxUpload + 1
		r.Body = &beforeRead{r.Body, func() { t.Fatal("read a known oversized request") }}
		r.Header.Set("Authorization", "Bearer "+member)
		r.Header.Set("Idempotency-Key", testKey)
		r.Header.Set("Content-Type", "multipart/form-data; boundary=sample")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})
	for _, tc := range []struct {
		name           string
		file, epilogue int64
		status         int
	}{
		{"oversized epilogue", 0, maxUpload, 413},
		{"one byte over", limit + 1, 0, 413},
		{"at limit", limit, 0, 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := io.MultiReader(strings.NewReader(prefix), io.LimitReader(zeroReader{}, tc.file),
				strings.NewReader(suffix), io.LimitReader(zeroReader{}, tc.epilogue))
			r := httptest.NewRequestWithContext(t.Context(), "POST", mediaPath, body)
			r.Header.Set("Authorization", "Bearer "+member)
			r.Header.Set("Idempotency-Key", testKey)
			r.Header.Set("Content-Type", "multipart/form-data; boundary=sample")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (request_id=%s)", rec.Code, tc.status, rec.Header().Get("X-Request-ID"))
			}
		})
	}
	var originals, size, receipts int64
	err := db.QueryRow(t.Context(), `SELECT count(*), coalesce(min(byte_size), 0),
        (SELECT count(*) FROM api_writes) FROM media`).Scan(&originals, &size, &receipts)
	if err != nil {
		t.Fatal(err)
	}
	if originals != 1 || size != limit || receipts != 1 {
		t.Fatalf("originals=%d min_bytes=%d receipts=%d, want 1, %d, 1", originals, size, receipts, limit)
	}
}

type downloadRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (w *downloadRecorder) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline
	return nil
}

func TestDownloadDeadline(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	id := sendFile(t, h, 201, member, testKey, "file", "example")
	get := func(ctx context.Context) time.Time {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, "GET", mediaPath+"/"+id+"/content", nil)
		r.Header.Set("Authorization", "Bearer "+member)
		w := &downloadRecorder{ResponseRecorder: httptest.NewRecorder()}
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Body.String() != "example" {
			t.Fatal("could not retrieve original")
		}
		return w.deadline
	}
	start := time.Now()
	if end := get(t.Context()); end.Before(start.Add(transferTimeout)) || end.After(time.Now().Add(transferTimeout)) {
		t.Fatal("download did not get the file transfer budget")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if deadline, _ := ctx.Deadline(); !get(ctx).Equal(deadline) {
		t.Fatal("download ignored the caller's deadline")
	}
}

type beforeRead struct {
	io.ReadCloser
	before func()
}

func (b *beforeRead) Read(p []byte) (int, error) {
	if b.before != nil {
		b.before()
		b.before = nil
	}
	return b.ReadCloser.Read(p)
}

func TestSlowUpload(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	// Make both socket deadlines shorter than the database budget. The
	// client waits for the server to accept the upload before sending bytes.
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ReadTimeout = 3 * time.Second
	srv.Config.WriteTimeout = 3 * time.Second
	srv.Start()
	defer srv.Close()
	body := "--example\r\nContent-Disposition: form-data; name=\"file\"\r\n\r\n" + strings.Repeat("x", 600) + "\r\n--example--\r\n"
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+mediaPath, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Expect", "100-continue")
	r.Header.Set("Content-Type", "multipart/form-data; boundary=example")
	r.Header.Set("Authorization", "Bearer "+member)
	r.Header.Set("Idempotency-Key", testKey)
	r.Body = &beforeRead{r.Body, func() { time.Sleep(databaseTimeout + time.Second) }}
	client := srv.Client()
	client.Timeout = 15 * time.Second
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("slow upload returned %d", resp.StatusCode)
	}
}

func TestUploadRoleChanged(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = &beforeRead{r.Body, func() {
			if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
				t.Fatal(err)
			}
		}}
		h.ServeHTTP(w, r)
	})
	sendFile(t, handler, 403, member, testKey, "file", "example")
	requireNoUpload(t, db)
}

func TestUploadSessionRevoked(t *testing.T) {
	t.Parallel()
	b, owner, link := webFixture(t)
	if _, err := owner.Exec(t.Context(), "UPDATE users SET role='member' WHERE username='reader'"); err != nil {
		t.Fatal(err)
	}
	b.register(t, link)
	body, contentType := multipartBody(t, "file", "example")
	r := b.request(t, "POST", "/media", nil)
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Idempotency-Key", testKey)
	r.ContentLength = int64(body.Len())
	revoked := false
	r.Body = &beforeRead{io.NopCloser(body), func() {
		b.call(t, 204, "POST", "/auth/logout", nil)
		revoked = true
	}}
	b.send(t, r, 401)
	if !revoked {
		t.Fatal("upload was rejected before reading the body")
	}
	requireNoUpload(t, owner)
}

func requireNoUpload(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	var empty bool
	if err := db.QueryRow(t.Context(), "SELECT NOT EXISTS(SELECT FROM media) AND NOT EXISTS(SELECT FROM api_writes)").Scan(&empty); err != nil || !empty {
		t.Fatalf("lost access while uploading but stored a file or receipt: %v", err)
	}
}
