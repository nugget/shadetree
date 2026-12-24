package preview

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRendererOrigin(t *testing.T) {
	t.Parallel()
	if c, err := New(""); c != nil || err != nil {
		t.Fatal("expected disabled renderer")
	}
	for _, origin := range []string{"http://preview:8081", "https://[::1]:9000"} {
		if _, err := New(origin); err != nil {
			t.Fatal(err)
		}
	}
	for _, origin := range []string{"http://:1234", "http://host", "ftp://host:8081", "http://host:0", "http://host:70000",
		"http://secret@host:8081", "http://host:8081/", "http://host:8081?private", "http://host:8081#private"} {
		if _, err := New(origin); err == nil || strings.Contains(err.Error(), "private") {
			t.Error("accepted invalid renderer or exposed URL")
		}
	}
}

func TestSupported(t *testing.T) {
	t.Parallel()
	for _, head := range []string{"%PDF-1.7", "\xff\xd8\xff", "\x89PNG\r\n\x1a\n", "RIFFxxxxWEBPVP8 ", "GIF89a",
		"MM\x00*00000000", "II*\x0000000000", "\x00\x00\x00\x18ftypheic", "\x00\x00\x00\x18ftypavif"} {
		if !Supported([]byte(head)) {
			t.Errorf("unrecognized signature %q", head)
		}
	}
	for _, head := range []string{"", "text", "<svg></svg>", "From: test@example.com", "\x00\x00\x00\x18ftypisom"} {
		if Supported([]byte(head)) {
			t.Error("accepted unsupported content")
		}
	}
}

func testJPEG(t *testing.T, width int) string {
	t.Helper()
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewGray(image.Rect(0, 0, width, 10)), nil); err != nil {
		t.Fatal(err)
	}
	return data.String()
}

func TestRendererFailure(t *testing.T) {
	t.Parallel()
	good := testJPEG(t, 50)
	for _, tc := range []struct {
		name       string
		code       int
		mime, body string
	}{
		{"redirect", 307, "image/jpeg", good},
		{"busy", 503, "image/jpeg", good},
		{"type", 200, "text/html", good},
		{"invalid", 200, "image/jpeg", "bad\xff\xd9"},
		{"truncated", 200, "image/jpeg", good[:len(good)-5]},
		{"dimensions", 200, "image/jpeg", testJPEG(t, 321)},
		{"limit", 200, "image/jpeg", ""},
		{"unsupported", 422, "application/json", "private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tries atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/render/320" {
					t.Error("followed redirect")
				}
				if tries.Add(1) > 1 {
					w.Header().Set("Content-Type", "image/jpeg")
					if _, err := io.WriteString(w, good); err != nil {
						t.Error(err)
					}
					return
				}
				w.Header().Set("Location", "/elsewhere")
				w.Header().Set("Content-Type", tc.mime)
				if tc.name == "limit" {
					w.Header().Set("Content-Length", strconv.Itoa(MaxJPEG+1))
				}
				w.WriteHeader(tc.code)
				if _, err := io.WriteString(w, tc.body); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			c, err := New(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			load := func(context.Context) ([]byte, error) { return []byte("%PDF-1.7"), nil }
			if data, err := c.Get(t.Context(), "id", View{Thumbnail, 1}, load); data != nil || (tc.code == 422 && err != nil) || (tc.code != 422 && !errors.Is(err, ErrUnavailable)) {
				t.Errorf("unexpected renderer response %v", err)
			}
			if data, err := c.Get(t.Context(), "id", View{Thumbnail, 1}, load); err != nil || data == nil || data.Page != 1 || data.Pages != 0 || string(data.JPEG) != good {
				t.Error("failed request poisoned cache")
			}
		})
	}
}

func TestConcurrentReads(t *testing.T) {
	t.Parallel()
	data := testJPEG(t, 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		if _, err := io.WriteString(w, data); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	c, err := New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var loads atomic.Int32
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			got, err := c.Get(t.Context(), "same", View{Detail, 1}, func(context.Context) ([]byte, error) {
				loads.Add(1)
				return []byte(data), nil
			})
			if err != nil || got == nil || got.Page != 0 || string(got.JPEG) != data {
				t.Error("missing preview")
			}
		})
	}
	group.Wait()
	if loads.Load() != 1 {
		t.Error("concurrent requests repeated the original read")
	}
	c.slot <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Get(ctx, "new", View{Thumbnail, 1}, nil); !errors.Is(err, ErrUnavailable) {
		t.Error("did not cancel queued job")
	}
	<-c.slot
}

func TestCacheLimits(t *testing.T) {
	t.Parallel()
	c, err := New("http://worker:8081")
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxEntries + 1 {
		c.remember(key{strconv.Itoa(i), View{Thumbnail, 1}}, &Image{JPEG: []byte{1}})
	}
	if len(c.images) != maxEntries || c.Cached("0", View{Thumbnail, 1}) != nil {
		t.Error("entry limit not enforced")
	}
	backing := make([]byte, MaxJPEG)
	for i := range maxBytes/MaxJPEG + 1 {
		c.remember(key{strconv.Itoa(i), View{Detail, 1}}, &Image{JPEG: backing[:1]})
	}
	if c.used != maxBytes || len(c.images) != maxBytes/MaxJPEG || c.Cached("0", View{Detail, 1}) != nil {
		t.Error("memory limit not enforced")
	}
}

func TestPDFPageIdentity(t *testing.T) {
	t.Parallel()
	data := testJPEG(t, 30)
	for _, tc := range []struct{ page, pages string }{
		{"", ""}, {"1", "3"}, {"2", ""}, {"", "3"}, {"2", "1"}, {"2", "03"}, {"2", "2147483648"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set(PageHeader, tc.page)
			w.Header().Set(PagesHeader, tc.pages)
			if _, err := io.WriteString(w, data); err != nil {
				t.Error(err)
			}
		}))
		c, err := New(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		view := View{Detail, 2}
		img, err := c.Get(t.Context(), "pdf", view, func(context.Context) ([]byte, error) { return []byte("%PDF-1.7"), nil })
		server.Close()
		if !errors.Is(err, ErrUnavailable) || img != nil || c.Cached("pdf", view) != nil {
			t.Errorf("accepted inconsistent page headers %+v", tc)
		}
	}
}
