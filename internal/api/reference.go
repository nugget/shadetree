package api

import (
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed openapi.json
var openAPI string

//go:embed scalar/index.html
var referencePage string

//go:embed scalar/init.js
var referenceInit string

//go:embed scalar/standalone.js.gz
var scalarBundle string

//go:embed scalar/LICENSE
var scalarLicense string

// The explorer handles bearer tokens. Keep scripts and requests on this
// origin, including when the host is behind an HTTPS proxy. Scalar injects
// its own styles and uses blob workers for syntax highlighting.
const referencePolicy = "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; " +
	"script-src 'self'; connect-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data:; worker-src 'self' blob:"

func (s server) reference(mux *routeMux) {
	mux.HandleFunc("GET /api/v1/openapi.json", static("application/json", openAPI))
	mux.HandleFunc("GET /api/v1/docs/{$}", static("text/html; charset=utf-8", referencePage))
	mux.HandleFunc("GET /api/v1/docs/init.js", static("text/javascript", referenceInit))
	mux.HandleFunc("GET /api/v1/docs/scalar.js", s.compressedScript(scalarBundle, referencePolicy))
	mux.HandleFunc("GET /api/v1/docs/LICENSE", static("text/plain; charset=utf-8", scalarLicense))
}

func staticHeaders(w http.ResponseWriter, contentType, policy string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Security-Policy", policy)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
}

// Hash each embedded file when registering its handler. Revalidate on
// every page load so the first request after an upgrade sees new bytes.
func contentTag(content string) string {
	return fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(content)))
}

func static(contentType, content string) http.HandlerFunc {
	tag := contentTag(content)
	return func(w http.ResponseWriter, r *http.Request) {
		staticHeaders(w, contentType, referencePolicy)
		w.Header().Set("ETag", tag)
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(content))
	}
}

func (s server) compressedScript(bundle, policy string) http.HandlerFunc {
	// Both representations derive from the same embedded gzip stream.
	// Give each a distinct strong validator even when the URL is shared.
	encoded := contentTag(bundle)
	identity := `"identity-` + encoded[1:]
	// Browsers generally accept gzip. Only keep the expanded script in
	// memory if a client needs it, and bound expansion of a bad bundle.
	expand := sync.OnceValues(func() (string, error) {
		reader, err := gzip.NewReader(strings.NewReader(bundle))
		if err != nil {
			return "", fmt.Errorf("open embedded script: %w", err)
		}
		var body strings.Builder
		const limit = 8 << 20
		n, err := io.Copy(&body, io.LimitReader(reader, limit+1))
		if n > limit {
			err = errors.New("expanded script exceeds 8 MiB")
		}
		if err := errors.Join(err, reader.Close()); err != nil {
			return "", fmt.Errorf("expand embedded script: %w", err)
		}
		return body.String(), nil
	})
	return func(w http.ResponseWriter, r *http.Request) {
		staticHeaders(w, "text/javascript", policy)
		w.Header().Set("Vary", "Accept-Encoding")
		for encoding := range strings.SplitSeq(r.Header.Get("Accept-Encoding"), ",") {
			if strings.EqualFold(strings.TrimSpace(encoding), "gzip") {
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("ETag", encoded)
				http.ServeContent(w, r, "", time.Time{}, strings.NewReader(bundle))
				return
			}
		}
		body, err := expand()
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			s.requestLogger(r.Context()).ErrorContext(r.Context(), "expand script bundle failed", "status", http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", identity)
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(body))
	}
}
