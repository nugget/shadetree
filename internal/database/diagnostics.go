package database

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Failure contains only fixed labels, a validated SQLSTATE when available
// and timing for the failed stage of a [Write]. An empty Stage means the
// error has no transaction timing. Unavailable identifies connection failures,
// timeouts and PostgreSQL connection exceptions or operator intervention.
type Failure struct {
	Cause        string
	SQLState     string
	Unavailable  bool
	Stage        string
	StageElapsed time.Duration
}

// Diagnose classifies err for logs and availability decisions without
// exposing driver text or submitted values. It sees through [Redact].
// A nil error returns the zero [Failure].
func Diagnose(err error) Failure {
	if err == nil {
		return Failure{}
	}
	var f Failure
	var stage *stageError
	if errors.As(err, &stage) {
		f.Stage, f.StageElapsed = stage.name, stage.elapsed
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && validSQLState(pgErr.Code) {
		f.SQLState = pgErr.Code
	}
	var connectErr *pgconn.ConnectError
	var netErr net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		f.Cause, f.Unavailable = "deadline_exceeded", true
	case pgconn.Timeout(err):
		f.Cause, f.Unavailable = "timeout", true
	case errors.As(err, &connectErr):
		f.Cause, f.Unavailable = "connect_failed", true
	case errors.Is(err, pgconn.ErrConnClosed), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		f.Cause, f.Unavailable = "connection_lost", true
	case errors.As(err, &netErr):
		f.Cause, f.Unavailable = "network_error", true
	case pgErr != nil:
		f.Cause = "postgres"
		f.Unavailable = strings.HasPrefix(f.SQLState, "08") || strings.HasPrefix(f.SQLState, "57")
	default:
		f.Cause = "internal"
	}
	return f
}

func validSQLState(code string) bool {
	if len(code) != 5 {
		return false
	}
	for _, c := range code {
		if (c < '0' || c > '9') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

type stageError struct {
	name    string
	elapsed time.Duration
	err     error
}

func (e *stageError) Error() string { return e.name + ": " + e.err.Error() }
func (e *stageError) Unwrap() error { return e.err }

// Keep the more specific receipt or insert stage inside a write callback.
func atStage(err error, name string, started time.Time) error {
	var inner *stageError
	if err == nil || errors.As(err, &inner) {
		return err
	}
	return &stageError{name: name, elapsed: time.Since(started), err: err}
}
