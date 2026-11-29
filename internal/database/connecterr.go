package database

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

// connectFailure reports a failed connection by its cause alone. pgx builds
// its connection errors from the connection string's user, database, and
// hosts, and the server's errors can quote startup parameters. When a
// password is quoted or encoded wrongly, part of it can land in any of those,
// so none of that text is repeated. errors.Is and errors.As still reach the
// underlying error.
type connectFailure struct {
	reason string
	cause  error
}

func (e *connectFailure) Error() string { return "connect to database: " + e.reason }

func (e *connectFailure) Unwrap() error { return e.cause }

// refusalReasons explains the SQLSTATE codes a server most often sends while
// refusing a connection.
var refusalReasons = map[string]string{
	"28P01": "password authentication failed",
	"28000": "pg_hba.conf or the role does not allow this connection",
	"3D000": "the database does not exist",
	"53300": "too many connections",
	"57P03": "the server is not accepting connections yet",
}

// newConnectFailure classifies err, checking a server refusal first because it
// is the most specific cause; it falls back to a generic reason rather than
// any of err's text.
func newConnectFailure(err error) error {
	reason := "the connection failed"
	var pgErr *pgconn.PgError
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &pgErr):
		reason = "the server refused it with SQLSTATE " + pgErr.Code
		if known, ok := refusalReasons[pgErr.Code]; ok {
			reason += ": " + known
		}
	case errors.As(err, &dnsErr):
		reason = "a host name did not resolve"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "it timed out"
	case errors.Is(err, context.Canceled):
		reason = "it was canceled"
	case errors.Is(err, syscall.ECONNREFUSED):
		reason = "the server refused the network connection"
	}
	return &connectFailure{reason: reason, cause: err}
}

// Redact reports a connection failure by its cause alone, as [Open] does, for
// errors that arise after startup when a pool opens a new connection, such as
// after the server restarts. If err wraps a *[pgconn.ConnectError], Redact
// returns an error whose text is "connect to database: " followed by a short
// reason, such as "it timed out" or an SQLSTATE code. That replaces all of
// err's text, including context wrapped around it, so redact a query error
// before wrapping it. [errors.Is] and [errors.As] still reach err and the
// errors it wraps, whose text should not be logged. Any other error, including
// nil, is returned unchanged.
func Redact(err error) error {
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		return newConnectFailure(err)
	}
	return err
}

// Unavailable reports whether err means the database could not be reached or
// did not answer in time, rather than refusing a statement. That covers:
//   - a failed connection;
//   - a lost or closed connection;
//   - a timeout or a passed deadline;
//   - a server error of SQLSTATE class 08 (connection exception) or 57
//     (operator intervention), such as a server shutting down or not yet
//     accepting connections.
//
// Such a failure is usually temporary, so a caller can answer it as an
// outage, such as HTTP 503, rather than as a fault. Unavailable reports false
// for nil and for every other error, such as a constraint violation, and it
// sees through [Redact].
func Unavailable(err error) bool {
	var connectErr *pgconn.ConnectError
	var netErr net.Error
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return false
	case errors.As(err, &connectErr), pgconn.Timeout(err), errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, pgconn.ErrConnClosed), errors.As(err, &netErr),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return true
	case errors.As(err, &pgErr):
		return strings.HasPrefix(pgErr.Code, "08") || strings.HasPrefix(pgErr.Code, "57")
	}
	return false
}
