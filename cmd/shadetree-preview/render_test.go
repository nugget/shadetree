package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/preview"
)

func post(t *testing.T, h http.Handler, path, body string, status int) []byte {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/octet-stream")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != status {
		t.Fatalf("render status %d, want %d", rec.Code, status)
	}
	if status == 200 && rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal("missing JPEG type")
	}
	if status != 200 && rec.Body.Len() != 0 {
		t.Fatal("renderer disclosed error details")
	}
	if status == 200 && strings.HasPrefix(body, "%PDF-") && path != "/render/320" {
		page := "1"
		if strings.HasSuffix(path, "?page=2") {
			page = "2"
		}
		if rec.Header().Get(preview.PageHeader) != page || rec.Header().Get(preview.PagesHeader) != "2" {
			t.Fatal("wrong PDF page or total count")
		}
	}
	return rec.Body.Bytes()
}

func TestRendererInputs(t *testing.T) {
	t.Parallel()
	h := handler(slog.New(slog.DiscardHandler))
	post(t, h, "/render/321", "data", 400)
	for _, path := range []string{"/render/320?page=2", "/render/2048?page=0", "/render/2048?page=2&page=3", "/render/2048?page=2,foo", "/render/4096?size=1"} {
		post(t, h, path, "data", 400)
	}
	post(t, h, "/render/320", "", 422)
	post(t, h, "/render/2048", "<svg></svg>", 422)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/render/320", nil)
	r.Header.Set("Content-Type", "application/octet-stream")
	r.ContentLength = preview.MaxOriginal + 1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 413 {
		t.Errorf("large body returned %d", rec.Code)
	}
	if err := runme(t.Context(), io.Discard, io.Discard, nil, func(string) string { return "public" }); err == nil {
		t.Fatal("accepted an invalid bind address")
	}
}

func TestRendererBusy(t *testing.T) {
	t.Parallel()
	h := handler(slog.New(slog.DiscardHandler))
	reader, writer := io.Pipe()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/render/320", reader)
	r.Header.Set("Content-Type", "application/octet-stream")
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(httptest.NewRecorder(), r)
	}()
	defer func() {
		if err := writer.Close(); err != nil {
			t.Error(err)
		}
		<-done
	}()
	if _, err := writer.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	post(t, h, "/render/320", "other", 503)
}

// Letter-sized red page followed by a square blank page. Generate the
// cross-reference offsets to avoid depending on Poppler's repair mode.
func twoPages() string {
	const draw = "1 0 0 rg 0 0 612 792 re f\n"
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	var offsets []int
	for i, obj := range []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Contents 5 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(draw), draw),
	} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := b.Len()
	b.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	return b.String()
}

func TestNativeRenderer(t *testing.T) {
	if os.Getenv("SHADETREE_TEST_RENDERER") != "1" {
		t.Skip("use just preview-check for the native decoders")
	}
	var logs bytes.Buffer
	h := handler(slog.New(slog.NewJSONHandler(&logs, nil)))
	post(t, h, "/render/320", "%PDF-private invalid file", 422)
	if logs.Len() != 0 {
		t.Fatal("unexpected logging of decoder failure")
	}
	// Solid blue 64 x 32 pixels encoded by Apple ImageIO.
	heic, err := base64.StdEncoding.DecodeString("AAAAJGZ0eXBoZWljAAAAAG1pZjFNaVBybWlhZk1pSEJoZWljAAABhm1ldGEAAAAAAAAAIWhkbHIAAAAAAAAAAHBpY3QAAAAAAAAAAAAAAAAAAAAAJGRpbmYAAAAcZHJlZgAAAAAAAAABAAAADHVybCAAAAABAAAADnBpdG0AAAAAAAEAAAAjaWluZgAAAAAAAQAAABVpbmZlAgAAAAABAABodmMxAAAAAOZpcHJwAAAAxWlwY28AAAATY29scm5jbHgAAgACAAaAAAAADGNsbGkAywBAAAAAFGlzcGUAAAAAAAAAQAAAACAAAAAJaXJvdAAAAAAQcGl4aQAAAAADCAgIAAAAcWh2Y0MBA3AAAACwAAAAAAAe8AD8/fj4AAALA6AAAQAXQAEMAf//A3AAAAMAsAAAAwAAAwAecCShAAEAI0IBAQNwAAADALAAAAMAAAMAHqAUIEHBjCOIe5FlU3AgIGAIogABAAlEAcBhcshEU2QAAAAZaXBtYQAAAAAAAAABAAEGgQIDBYaEAAAAHmlsb2MAAAAARAAAAQABAAAAAQAAAboAAAA7AAAAAW1kYXQAAAAAAAAASwAAADcoAa+i9kaBfP/7bR6/25f//Zqk+w2tE8Tgv/iX1v7hRP6f/TtwyonicF/8S+t/cJd7KkU2dh/A")
	if err != nil {
		t.Fatal(err)
	}
	pixels := image.NewRGBA(image.Rect(0, 0, 800, 400))
	var jpg, pngData bytes.Buffer
	if err := jpeg.Encode(&jpg, pixels, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngData, pixels); err != nil {
		t.Fatal(err)
	}
	post(t, h, "/render/2048?page=3", twoPages(), 422)
	post(t, h, "/render/2048?page=2", pngData.String(), 422)
	post(t, h, "/render/4096", jpg.String(), 422)
	// Little-endian EXIF with orientation 6 (rotate 90 degrees clockwise).
	const orientation = "\xff\xe1\x00\x22Exif\x00\x00II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00"
	rotated := jpg.String()[:2] + orientation + jpg.String()[2:]
	for _, tc := range []struct {
		name, path, original string
		width, height        int
	}{
		{"PDF detail", "/render/2048", twoPages(), 1583, 2048},
		{"PDF second page", "/render/2048?page=2", twoPages(), 2048, 2048},
		{"PDF zoom", "/render/4096?page=2", twoPages(), 4096, 4096},
		{"PDF thumbnail", "/render/320", twoPages(), 247, 320},
		{"rotated JPEG", "/render/320", rotated, 160, 320},
		{"HEIC", "/render/2048", string(heic), 64, 32},
		{"PNG", "/render/320", pngData.String(), 320, 160},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := post(t, h, tc.path, tc.original, 200)
			img, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds().Dx() != tc.width || img.Bounds().Dy() != tc.height || bytes.Contains(data, []byte("Exif")) {
				t.Fatalf("unexpected dimensions or metadata, bounds %v", img.Bounds())
			}
			if strings.HasPrefix(tc.name, "PDF") {
				r, g, b, _ := img.At(20, 20).RGBA()
				if strings.HasSuffix(tc.path, "?page=2") {
					if r < 60000 || g < 60000 || b < 60000 {
						t.Fatal("expected the blank second page")
					}
				} else if r < 60000 || g > 1000 || b > 1000 {
					t.Fatal("expected the red first page")
				}
			}
		})
	}
}
