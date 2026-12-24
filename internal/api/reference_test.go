package api

import (
	"crypto/sha512"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReference(t *testing.T) {
	t.Parallel()
	// Public reference files must work before an account or pool exists.
	handler := New(nil, slog.New(slog.DiscardHandler))
	for _, tc := range []struct {
		path, contentType, contains string
	}{
		{"openapi.json", "application/json", openAPI},
		{"docs/", "text/html; charset=utf-8", `src="./init.js"`},
		{"docs/init.js", "text/javascript", "url: '/api/v1/openapi.json'"},
		{"docs/LICENSE", "text/plain; charset=utf-8", "MIT License"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/"+tc.path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			if rec.Code != 200 || rec.Header().Get("Content-Type") != tc.contentType ||
				!strings.Contains(rec.Body.String(), tc.contains) {
				t.Fatalf("missing or incorrect public resource %s (%d)", tc.path, rec.Code)
			}
			checkAssetCache(t, handler, r.URL.Path, "", rec)
			csp := rec.Header().Get("Content-Security-Policy")
			for _, rule := range []string{"default-src 'none'", "script-src 'self'", "connect-src 'self'", "frame-ancestors 'none'"} {
				if !strings.Contains(csp, rule+";") {
					t.Errorf("missing policy %s", rule)
				}
			}
			if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Fatal("missing reference protection")
			}
		})
	}
	if !strings.Contains(referenceInit, "persistAuth: false") || strings.Contains(referencePage+referenceInit, "https://") {
		t.Fatal("keep the explorer local and authentication transient")
	}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "docs", 307}, {"GET", "docs/other", 404}, {"GET", "docs/standalone.js.gz", 404},
		{"POST", "docs/", 405}, {"PUT", "openapi.json", 405},
	} {
		r := httptest.NewRequestWithContext(t.Context(), tc.method, "/api/v1/"+tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != tc.status {
			t.Errorf("%s %s returned %d, want %d", tc.method, tc.path, rec.Code, tc.status)
		}
	}
}

func TestScalarIntegrity(t *testing.T) {
	t.Parallel()
	handler := New(nil, slog.New(slog.DiscardHandler))
	for _, encoding := range []string{"gzip, deflate, br", "gzip;q=0", ""} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/docs/scalar.js", nil)
		r.Header.Set("Accept-Encoding", encoding)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/javascript" || rec.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("unexpected script response for %q", encoding)
		}
		checkAssetCache(t, handler, r.URL.Path, encoding, rec)
		if strings.HasPrefix(encoding, "gzip,") {
			if rec.Header().Get("Content-Encoding") != "gzip" || rec.Body.String() != scalarBundle {
				t.Fatal("expected the embedded gzip stream")
			}
			continue
		}
		hash := sha512.Sum384(rec.Body.Bytes())
		if rec.Header().Get("Content-Encoding") != "" || !strings.Contains(referencePage, `integrity="sha384-`+base64.StdEncoding.EncodeToString(hash[:])+`"`) {
			t.Fatal("uncompressed script differs from the page's integrity pin")
		}
	}
}

func assetRequest(t *testing.T, handler http.Handler, path, encoding, match string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
	if encoding != "" {
		r.Header.Set("Accept-Encoding", encoding)
	}
	if match != "" {
		r.Header.Set("If-None-Match", match)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

func checkAssetCache(t *testing.T, h http.Handler, path, encoding string, original *httptest.ResponseRecorder) {
	t.Helper()
	tag := original.Header().Get("ETag")
	if len(tag) < 3 || tag[0] != '"' || tag[len(tag)-1] != '"' || original.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("missing cache validator at %s", path)
	}
	repeat := assetRequest(t, h, path, encoding, tag)
	if repeat.Code != 304 || repeat.Body.Len() != 0 || repeat.Header().Get("ETag") != tag ||
		repeat.Header().Get("Cache-Control") != "no-cache" || repeat.Header().Get("Vary") != original.Header().Get("Vary") {
		t.Fatalf("failed to revalidate %s (%s), status %d", path, encoding, repeat.Code)
	}
}

func TestPublishedAssetChanges(t *testing.T) {
	t.Parallel()
	const path = "/app/example.js"
	first := assetRequest(t, static("text/javascript", "one"), path, "", "")
	tag := first.Header().Get("ETag")
	unchanged := assetRequest(t, static("text/javascript", "one"), path, "", tag)
	if unchanged.Code != 304 {
		t.Fatal("identical bytes acquired a new validator on restart")
	}
	second := assetRequest(t, static("text/javascript", "two"), path, "", tag)
	if second.Code != 200 || second.Body.String() != "two" || second.Header().Get("ETag") == tag {
		t.Fatal("new release did not replace the cached file on the next request")
	}
}

func TestScriptEncodingValidators(t *testing.T) {
	t.Parallel()
	s := server{log: slog.New(slog.DiscardHandler)}
	h := s.compressedScript(mapWorker, mapPolicy)
	const path = "/app/maplibre-gl-worker.mjs"
	zipped := assetRequest(t, h, path, "gzip", "")
	checkAssetCache(t, h, path, "gzip", zipped)
	plain := assetRequest(t, h, path, "gzip;q=0", zipped.Header().Get("ETag"))
	if plain.Code != 200 || plain.Header().Get("Content-Encoding") != "" || plain.Header().Get("ETag") == zipped.Header().Get("ETag") {
		t.Fatal("identity and gzip shared a strong validator")
	}
	checkAssetCache(t, h, path, "", plain)
}
