package api

import (
	"bytes"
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
	var thumbnail, detail bytes.Buffer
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
		if inspect != nil {
			inspect(r)
		}
		data := thumbnail.Bytes()
		switch r.URL.Path {
		case "/render/320":
		case "/render/2048":
			data = detail.Bytes()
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
	request(t, h, 400, "GET", path+"/preview?page=1", member, "", "")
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
			id := sendFile(t, h, 201, member, testKey, "file", thumbnailPNG(t))
			r := httptest.NewRequestWithContext(t.Context(), "GET", mediaPath+"/"+id+"/preview", nil)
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
