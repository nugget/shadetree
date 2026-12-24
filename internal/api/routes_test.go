package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

func TestRegisteredRoutes(t *testing.T) {
	t.Parallel()
	t.Run("bearer only", func(t *testing.T) { checkRegisteredRoutes(t, server{}) })
	t.Run("browser enabled", func(t *testing.T) { checkRegisteredRoutes(t, server{web: &webAuth{}}) })

	// The OpenAPI contract checks every mapped operation in both directions.
	// Exercise the declared JSON writes through the actual authentication stack.
	b, db, link := webFixture(t)
	b.register(t, link)
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='admin' WHERE username='reader'"); err != nil {
		t.Fatal(err)
	}
	for path, methods := range readReference(t).Paths {
		for method, op := range methods {
			if _, ok := op.RequestBody.Content["application/json"]; !ok {
				continue
			}
			verb := strings.ToUpper(method)
			t.Run(verb+" "+path, func(t *testing.T) {
				checkJSONWrite(t, b, verb, path, op)
			})
		}
	}
}

func checkRegisteredRoutes(t *testing.T, s server) {
	t.Helper()
	want := map[string]bool{
		"GET /healthz":               true,
		"GET /api/v1/openapi.json":   true,
		"GET /api/v1/docs/{$}":       true,
		"GET /api/v1/docs/init.js":   true,
		"GET /api/v1/docs/scalar.js": true,
		"GET /api/v1/docs/LICENSE":   true,
	}
	for pattern := range s.publicRoutes() {
		want[pattern] = true
	}
	for pattern := range s.archiveRoutes() {
		want[pattern] = true
	}
	if s.web != nil {
		for pattern := range s.webRoutes() {
			want[pattern] = true
		}
		for _, path := range browserPagePaths {
			want["GET "+path] = true
		}
		want["GET /app/accounts"] = true
		want["GET /app/exifr/LICENSE"] = true
		want["GET /api/v1/auth/{$}"] = true
		want["GET /api/v1/auth/auth.js"] = true
	}
	for _, pattern := range s.routes().patterns {
		if !want[pattern] {
			t.Errorf("%s bypasses the route maps and public page list", pattern)
		}
		delete(want, pattern)
	}
	for pattern := range want {
		t.Errorf("%s was not registered", pattern)
	}
}

func checkJSONWrite(t *testing.T, b *browser, method, path string, op operation) {
	t.Helper()
	limit := store.MaxRecordBytes
	if method+" /api/v1"+path == replaceSetPattern {
		limit = store.MaxMeasurementSetBytes
	}
	tag := `"version"`
	// Site settings apply a partial update to the version the editor read.
	if "/api/v1"+path == settingsPath {
		rec := httptest.NewRecorder()
		b.h.ServeHTTP(rec, b.request(t, "GET", path, nil))
		tag = rec.Header().Get("ETag")
		if rec.Code != http.StatusOK || tag == "" {
			t.Fatal("missing current site settings version")
		}
	}
	var retryable, versioned bool
	for _, p := range op.Parameters {
		switch p.Name {
		case "Idempotency-Key":
			retryable = true
		case "If-Match":
			versioned = true
		}
	}
	request := func(body string) *http.Request {
		// Each finish consumes its challenge, even on a malformed request.
		switch path {
		case enroll + "finish":
			b.begin(t, enroll, "")
		case loginPath + "finish":
			b.begin(t, loginPath, "")
		}
		r := b.request(t, method, strings.ReplaceAll(path, "{id}", carID), body)
		if retryable {
			r.Header.Set("Idempotency-Key", testKey)
		}
		if versioned {
			r.Header.Set("If-Match", tag)
		}
		return r
	}
	// The encoded string includes two quotes. Exceed the limit by one byte.
	large := request(strings.Repeat("x", limit-1))
	b.send(t, large, http.StatusRequestEntityTooLarge)
	wrongType := request("")
	wrongType.Header.Set("Content-Type", "text/plain")
	b.send(t, wrongType, http.StatusUnsupportedMediaType)
	if versioned {
		missing := request("")
		missing.Header.Del("If-Match")
		b.send(t, missing, http.StatusPreconditionRequired)
	}
}
