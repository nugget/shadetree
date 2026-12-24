package api

import (
	"compress/gzip"
	_ "embed"
	"errors"
	"io"
	"net/http"
	"strings"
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

func (s server) reference(mux *http.ServeMux) {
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

func static(contentType, content string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		staticHeaders(w, contentType, referencePolicy)
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(content))
	}
}

func (s server) compressedScript(bundle, policy string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		staticHeaders(w, "text/javascript", policy)
		s.serveScript(w, r, bundle)
	}
}

func (s server) serveScript(w http.ResponseWriter, r *http.Request, bundle string) {
	w.Header().Set("Vary", "Accept-Encoding")
	// Serve the precompressed bundle to browsers. Fall back to identity
	// for clients that omit gzip or specify a quality factor such as q=0.
	for encoding := range strings.SplitSeq(r.Header.Get("Accept-Encoding"), ",") {
		if strings.EqualFold(strings.TrimSpace(encoding), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader(bundle))
			return
		}
	}
	reader, err := gzip.NewReader(strings.NewReader(bundle))
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		s.log.ErrorContext(r.Context(), "open script bundle failed")
		return
	}
	if r.Method != http.MethodHead {
		// Bound the cost of a malformed replacement bundle.
		if _, err := io.CopyN(w, reader, 8<<20); !errors.Is(err, io.EOF) {
			s.log.ErrorContext(r.Context(), "write script bundle failed")
		}
	}
	if err := reader.Close(); err != nil {
		s.log.ErrorContext(r.Context(), "close script bundle failed")
	}
}
