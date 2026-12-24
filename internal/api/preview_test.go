package api

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/nugget/shadetree/internal/preview"
)

func testRenderer(t *testing.T, inspect func(*http.Request)) *preview.Client {
	t.Helper()
	var thumbnail, detail, portrait bytes.Buffer
	if err := jpeg.Encode(&portrait, image.NewGray(image.Rect(0, 0, 768, 1024)), nil); err != nil {
		t.Fatal(err)
	}
	for size, buf := range map[int]*bytes.Buffer{160: &thumbnail, 1024: &detail} {
		if err := jpeg.Encode(buf, image.NewGray(image.Rect(0, 0, size, size/2)), nil); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/octet-stream" ||
			r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Shadetree-Session") != "" {
			t.Error("unexpected renderer request headers")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if inspect != nil {
			r.Body = io.NopCloser(bytes.NewReader(body))
			inspect(r)
		}
		data := thumbnail.Bytes()
		switch r.URL.Path {
		case "/render/320":
		case "/render/2048", "/render/4096":
			data = detail.Bytes()
			if preview.IsPDF(body) {
				page := r.URL.Query().Get("page")
				if page == "" {
					page = "1"
				}
				if n, ok := preview.ParsePage(page); !ok || n > 80 {
					w.WriteHeader(http.StatusUnprocessableEntity)
					return
				}
				w.Header().Set(preview.PageHeader, page)
				w.Header().Set(preview.PagesHeader, "80")
				if page != "2" && page != "78" {
					data = portrait.Bytes()
				}
			}
		default:
			t.Error("unexpected renderer path")
		}
		w.Header().Set("Content-Type", "image/jpeg")
		if _, err := w.Write(data); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	client, err := preview.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestPreviewAccess(t *testing.T) {
	t.Parallel()
	var renders atomic.Int32
	original := thumbnailPNG(t)
	client := testRenderer(t, func(r *http.Request) {
		renders.Add(1)
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != original {
			t.Error("renderer did not receive original bytes")
		}
	})
	h, db, member, admin := historyWithPreviews(t, client)
	id := sendFile(t, h, 201, member, testKey, "file", original, "content_type", "text/html")
	duplicate := sendFile(t, h, 201, member, nextKey, "file", original)
	unsupported := sendFile(t, h, 201, member, fillKey, "file", "<svg/>", "content_type", "image/png")
	if _, err := db.Exec(t.Context(), "UPDATE users SET role=CASE WHEN username='tech' THEN 'viewer' ELSE 'admin' END"); err != nil {
		t.Fatal(err)
	}
	path := mediaPath + "/" + id
	request(t, h, 401, "GET", path+"/thumbnail", "", "", "")
	for _, suffix := range []string{"/preview?page=0", "/preview?page=01", "/preview?page=-1", "/preview?page=2147483648",
		"/preview?page=1&page=2", "/preview?size=320", "/preview?other", "/thumbnail?page=1"} {
		request(t, h, 400, "GET", path+suffix, member, "", "")
	}
	request(t, h, 401, "GET", path+"/preview?page=0", "", "", "")
	request(t, h, 204, "GET", path+"/preview?page=2", member, "", "")
	request(t, h, 204, "GET", path+"/preview?size=4096", member, "", "")
	request(t, h, 400, "GET", path+"/thumbnail", member, "", "{}")
	request(t, h, 400, "GET", mediaPath+"/bad/thumbnail", member, "", "")
	request(t, h, 404, "GET", mediaPath+"/"+otherID+"/preview", member, "", "")
	request(t, h, 204, "GET", mediaPath+"/"+unsupported+"/preview", member, "", "")
	for _, suffix := range []string{"/thumbnail", "/preview"} {
		for _, copyID := range []string{id, duplicate} {
			res := request(t, h, 200, "GET", mediaPath+"/"+copyID+suffix, member, "", "")
			if res.Header().Get("Cache-Control") != "no-store" || res.Header().Get("X-Content-Type-Options") != "nosniff" || res.Header().Get("Content-Type") != "image/jpeg" || res.Header().Get("Content-Disposition") != "" {
				t.Fatal("unsafe preview headers")
			}
			img, err := jpeg.Decode(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			if (img.Bounds().Dx() == 160) != (suffix == "/thumbnail") {
				t.Fatal("wrong preview size")
			}
		}
	}
	tag := request(t, h, 200, "GET", path, admin, "", "").Header().Get("ETag")
	request(t, h, 204, "DELETE", path, admin, tag, "")
	request(t, h, 404, "GET", path+"/preview", member, "", "")
	request(t, h, 404, "GET", path+"/thumbnail", admin, "", "")
	request(t, h, 200, "GET", mediaPath+"/"+duplicate+"/preview", member, "", "")
	if renders.Load() != 2 {
		t.Errorf("renderer called %d times", renders.Load())
	}
}

func TestPreviewPageUsesOriginalBytes(t *testing.T) {
	t.Parallel()
	var renders atomic.Int32
	h, _, member, _ := historyWithPreviews(t, testRenderer(t, func(*http.Request) { renders.Add(1) }))
	for _, tc := range []struct{ key, content, name, mime, page string }{
		{testKey, "%PDF-1.7", "receipt.bin", "application/octet-stream", "1"},
		{nextKey, thumbnailPNG(t), "photo.pdf", "application/pdf", ""},
	} {
		id := sendFile(t, h, 201, member, tc.key, "file", tc.content, "original_filename", tc.name, "content_type", tc.mime)
		info := request(t, h, 200, "GET", mediaPath+"/"+id, member, "", "")
		if (info.Header().Get("X-Shadetree-Original-Format") == "pdf") != (tc.page != "") {
			t.Error("format followed submitted metadata")
		}
		for _, suffix := range []string{"/thumbnail", "/preview"} {
			for range 2 {
				res := request(t, h, 200, "GET", mediaPath+"/"+id+suffix, member, "", "")
				if got := res.Header().Get("X-Shadetree-Preview-Page"); got != tc.page {
					t.Errorf("%s %s page = %q, want %q", tc.name, suffix, got, tc.page)
				}
			}
		}
	}
	if renders.Load() != 4 {
		t.Errorf("renderer called %d times, want four uncached reads", renders.Load())
	}
}

func TestPreviewUnavailable(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	id := sendFile(t, h, 201, member, testKey, "file", thumbnailPNG(t))
	request(t, h, 204, "GET", mediaPath+"/"+id+"/thumbnail", member, "", "")
	request(t, h, 404, "GET", mediaPath+"/"+otherID+"/preview", member, "", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "private", http.StatusServiceUnavailable) }))
	defer server.Close()
	client, err := preview.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	h, _, member, _ = historyWithPreviews(t, client)
	original := thumbnailPNG(t)
	id = sendFile(t, h, 201, member, testKey, "file", original)
	request(t, h, 503, "GET", mediaPath+"/"+id+"/preview", member, "", "")
	if request(t, h, 200, "GET", mediaPath+"/"+id+"/content", member, "", "").Body.String() != original {
		t.Fatal("renderer failure changed download")
	}
}

func TestShutdownDuringPreview(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	renderer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		stop()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer renderer.Close()
	client, err := preview.New(renderer.URL)
	if err != nil {
		t.Fatal(err)
	}
	h, _, member, _ := historyWithPreviews(t, client)
	id := sendFile(t, h, 201, member, testKey, "file", thumbnailPNG(t))
	r := httptest.NewRequestWithContext(WithServerShutdown(ctx), "GET", mediaPath+"/"+id+"/preview", nil)
	r.Header.Set("Authorization", "Bearer "+member)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if ctx.Err() != context.Canceled || rec.Code != http.StatusServiceUnavailable || rec.Body.String() != "{\"error\":\"Service Unavailable\"}\n" {
		t.Fatalf("interrupted preview returned %d", rec.Code)
	}
}

func TestPreviewRecheck(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		status      int
	}{
		{"withdrawn", "UPDATE media SET deleted=now()", 404},
		{"revoked", "UPDATE api_tokens SET revoked=now()", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			finish := make(chan struct{})
			client := testRenderer(t, func(*http.Request) { close(started); <-finish })
			h, db, member, _ := historyWithPreviews(t, client)
			id := sendFile(t, h, 201, member, testKey, "file", "%PDF-1.7")
			r := httptest.NewRequestWithContext(t.Context(), "GET", mediaPath+"/"+id+"/preview?page=2", nil)
			r.Header.Set("Authorization", "Bearer "+member)
			rec := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { defer close(done); h.ServeHTTP(rec, r) }()
			select {
			case <-started:
			case <-done:
				t.Fatal("request finished before rendering")
			}
			_, err := db.Exec(t.Context(), tc.query)
			close(finish)
			<-done
			if err != nil {
				t.Fatal(err)
			}
			if rec.Code != tc.status {
				t.Fatalf("late result returned %d", rec.Code)
			}
		})
	}
}

func TestPDFPages(t *testing.T) {
	t.Parallel()
	var renders atomic.Int32
	h, _, member, _ := historyWithPreviews(t, testRenderer(t, func(*http.Request) { renders.Add(1) }))
	id := sendFile(t, h, 201, member, testKey, "file", "%PDF-1.7")
	path := mediaPath + "/" + id + "/preview"
	for range 2 {
		for _, tc := range []struct{ query, page string }{
			{"", "1"}, {"?page=1&size=2048", "1"}, {"?page=2", "2"}, {"?page=2&size=4096", "2"}, {"?page=80", "80"},
		} {
			res := request(t, h, 200, "GET", path+tc.query, member, "", "")
			if res.Header().Get(preview.PageHeader) != tc.page || res.Header().Get(preview.PagesHeader) != "80" {
				t.Errorf("incorrect PDF headers for %s", tc.query)
			}
		}
	}
	if renders.Load() != 4 {
		t.Errorf("renderer called %d times, want four distinct renditions", renders.Load())
	}
	request(t, h, 204, "GET", path+"?page=81", member, "", "")
}

func TestMediaContext(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	id := sendFile(t, h, 201, member, testKey, "file", "%PDF-1.7", "original_filename", "receipt.bin", "content_type", "application/octet-stream")
	path := mediaPath + "/" + id
	tag := workTag(t, h, path, member)
	check := func(want string) {
		t.Helper()
		headers := request(t, h, 200, "GET", path, member, "", "").Header()
		if got := headers.Get("X-Shadetree-Vehicle-ID"); got != want {
			t.Errorf("vehicle = %q, want %q", got, want)
		}
		if headers.Get("X-Shadetree-Original-Format") != "pdf" || headers.Get("ETag") != tag {
			t.Error("links changed original format or metadata version")
		}
	}
	check("")
	reading := createdID(t, h, readingPath, member, workKey(101), standalone)
	link := func(key int, field, target string) string {
		return attachmentPath + "/" + createdID(t, h, attachmentPath, member, workKey(key), `{"media_id":"`+id+`","`+field+`":"`+target+`"}`)
	}
	remove := func(link string) {
		request(t, h, 204, "DELETE", link, admin, workTag(t, h, link, admin), "")
	}
	indirect := link(102, "odometer_reading_id", reading)
	check(carID)
	direct := link(103, "vehicle_id", carID)
	check(carID)
	shared := link(104, "vehicle_id", otherID)
	check("")
	remove(shared)
	check(carID)
	remove(indirect)
	check(carID)
	remove(direct)
	check("")
}
