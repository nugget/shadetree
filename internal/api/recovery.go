package api

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"runtime"

	"github.com/nugget/shadetree/internal/requestlog"
)

// Track final headers without buffering original files or previews.
type trackedResponse struct {
	http.ResponseWriter
	status int
}

// Unwrap lets http.ResponseController reach the socket for transfer deadlines.
func (w *trackedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *trackedResponse) WriteHeader(code int) {
	w.ResponseWriter.WriteHeader(code)
	if w.status == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.status = code
	}
}

func (w *trackedResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

// FlushError tracks the implicit 200 sent by a flush before the first write.
func (w *trackedResponse) FlushError() error {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// MaxBytesReader signals oversized requests through a private net/http
// interface on the original writer. It does not follow Unwrap.
func limitedBody(w http.ResponseWriter, body io.ReadCloser, limit int64) io.ReadCloser {
	if tracked, ok := w.(*trackedResponse); ok {
		w = tracked.ResponseWriter
	}
	return http.MaxBytesReader(w, body, limit)
}

// Wrap each registered handler after ServeMux has resolved the route pattern.
func (s server) serveRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, id := requestlog.Start(r.Context(), s.log, r.Pattern)
		w.Header().Set("X-Request-ID", id)
		r = r.WithContext(ctx)
		response := &trackedResponse{ResponseWriter: w}
		defer func() {
			// Only the exact sentinel means abort. A panic value may have
			// arbitrary methods, so never format or unwrap it.
			switch recover() {
			case nil:
				return
			case http.ErrAbortHandler:
				panic(http.ErrAbortHandler)
			}
			status := response.status
			if status == 0 {
				status = http.StatusInternalServerError
			}
			s.requestLogger(ctx).ErrorContext(ctx, "HTTP handler panic",
				"status", status, "response_started", response.status != 0, "stack", panicStack())
			if response.status != 0 {
				// Let net/http abort the transfer without logging the panic value.
				panic(http.ErrAbortHandler)
			}
			// Discard any staged cookies, lengths or other representation headers.
			clear(w.Header())
			w.Header().Set("X-Request-ID", id)
			apiHeaders(w)
			s.fail(r.Context(), w, status)
		}()
		next.ServeHTTP(response, r)
		if s.log.Enabled(ctx, slog.LevelDebug) && ctx.Err() == nil && r.Pattern != "GET /healthz" {
			status := response.status
			if status == 0 {
				status = http.StatusOK
			}
			s.requestLogger(ctx).DebugContext(ctx, "request complete", "status", status)
		}
	})
}

// Raw stacks can contain arguments. Keep only code locations, without
// absolute build paths, and bound the size of each diagnostic.
func panicStack() []string {
	var pcs [48]uintptr
	n := runtime.Callers(3, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	stack := make([]string, 0, n)
	for {
		frame, more := frames.Next()
		stack = append(stack, fmt.Sprintf("%s (%s:%d)", frame.Function, filepath.Base(frame.File), frame.Line))
		if !more {
			return stack
		}
	}
}
