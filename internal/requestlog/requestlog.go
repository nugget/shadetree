// Package requestlog carries a request's structured logger and timing through
// authentication, handlers and storage without recording request contents.
package requestlog

import (
	"context"
	"crypto/rand"
	"log/slog"
	"time"
)

type requestKey struct{}
type budgetKey struct{}

type request struct {
	log     *slog.Logger
	started time.Time
}

// Start returns a child of ctx and a fresh correlation ID for the response.
// Supply a non-nil logger and the registered route pattern after dispatch.
// Never use a client-supplied identifier or a request path.
func Start(ctx context.Context, log *slog.Logger, pattern string) (context.Context, string) {
	id := rand.Text()
	req := request{log: log.With("request_id", id, "route", pattern), started: time.Now()}
	return context.WithValue(ctx, requestKey{}, req), id
}

// WithTimeout bounds work like [context.WithTimeout] and starts a new timer
// for [Logger]. An earlier parent deadline shortens the reported budget.
// Call cancel when the work finishes.
func WithTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	start := time.Now()
	bounded, cancel := context.WithDeadline(ctx, start.Add(timeout))
	return context.WithValue(bounded, budgetKey{}, start), cancel
}

// Logger returns the request logger with elapsed milliseconds as of this call.
// Look it up when emitting an event. Outside a request it returns fallback.
func Logger(ctx context.Context, fallback *slog.Logger) *slog.Logger {
	req, ok := ctx.Value(requestKey{}).(request)
	if !ok {
		return fallback
	}
	now := time.Now()
	log := req.log.With("elapsed_ms", now.Sub(req.started).Milliseconds())
	if start, ok := ctx.Value(budgetKey{}).(time.Time); ok {
		if end, ok := ctx.Deadline(); ok {
			log = log.With("budget_ms", max(0, end.Sub(start).Milliseconds()),
				"budget_elapsed_ms", now.Sub(start).Milliseconds())
		}
	}
	return log
}
