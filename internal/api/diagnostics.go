package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/requestlog"
)

func (s server) requestLogger(ctx context.Context) *slog.Logger {
	return requestlog.Logger(ctx, s.log)
}

type shutdownKey struct{}

// WithServerShutdown marks the server lifetime in [http.Server.BaseContext].
// Requests canceled by shutdown may still have a connected client waiting
// for a response. A client disconnect cancels only the child request.
func WithServerShutdown(ctx context.Context) context.Context {
	return context.WithValue(ctx, shutdownKey{}, ctx.Done())
}

// Returning silently on shutdown would let net/http send an empty 200.
func (s server) handleCancellation(ctx context.Context, w http.ResponseWriter, operation string) bool {
	if ctx.Err() != context.Canceled {
		return false
	}
	stopped, _ := ctx.Value(shutdownKey{}).(<-chan struct{})
	select {
	case <-stopped:
		s.requestLogger(ctx).InfoContext(ctx, "request interrupted", "operation", operation,
			"cause", "server_shutdown", "status", http.StatusServiceUnavailable)
		s.fail(ctx, w, http.StatusServiceUnavailable)
	default:
		// The client disconnected. There is nobody left to answer.
	}
	return true
}

func (s server) databaseError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	ctx := r.Context()
	if s.handleCancellation(ctx, w, operation) {
		return
	}
	f := database.Diagnose(err)
	status := http.StatusInternalServerError
	if ctx.Err() == context.DeadlineExceeded {
		f.Cause = "deadline_exceeded"
		status = http.StatusServiceUnavailable
	} else if f.Unavailable {
		status = http.StatusServiceUnavailable
	}
	// The driver may include submitted values or credentials in its text.
	attrs := []slog.Attr{slog.String("operation", operation), slog.Int("status", status), slog.String("cause", f.Cause)}
	if f.SQLState != "" {
		attrs = append(attrs, slog.String("sqlstate", f.SQLState))
	}
	if f.Stage != "" {
		attrs = append(attrs, slog.String("stage", f.Stage), slog.Int64("stage_elapsed_ms", f.StageElapsed.Milliseconds()))
	}
	s.requestLogger(ctx).LogAttrs(ctx, slog.LevelError, "database request failed", attrs...)
	s.fail(ctx, w, status)
}
