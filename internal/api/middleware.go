package api

import (
	"context"
	"net/http"
	"time"
)

// requestTimeout is each request's budget for database work, authentication
// included. It stays well inside the server's write timeout, so a request
// stalled on the database still gets an answer.
const requestTimeout = 10 * time.Second

// maxRequestBody caps every request body but an upload's, in bytes: far
// beyond any JSON record a person enters.
const maxRequestBody = 1 << 20

// withDeadline gives each request timeout to finish its database work.
func withDeadline(next http.Handler, timeout time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// securityHeaders marks every response as private and inert: never cached,
// never sniffed into another type, never framed, and unable to load or run
// anything in a browser.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Cache-Control", "no-store")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// requestInfo carries what authenticate learns back out to the request log.
type requestInfo struct {
	user, token string
}

type requestInfoKey struct{}

// logRequests logs each request once it is answered, as "api request" with
// its method, path without the query, status, and duration, plus the user
// and token's public ID once authenticated.
func (h *handler) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &requestInfo{}
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r.WithContext(context.WithValue(r.Context(), requestInfoKey{}, info)))
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		attrs := []any{"method", r.Method, "path", r.URL.Path, "status", status, "duration_ms", time.Since(start).Milliseconds()}
		if info.token != "" {
			attrs = append(attrs, "user", info.user, "token", info.token)
		}
		h.logger.InfoContext(r.Context(), "api request", attrs...)
	})
}

// statusRecorder remembers the status a handler writes, for the log.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets [http.ResponseController] reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
