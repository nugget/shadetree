package database

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestConnectFailureOmitsConnectionText checks that each kind of connection
// error is reported by its cause, without the text pgx or the server attached,
// which can hold part of a mis-encoded password.
func TestConnectFailureOmitsConnectionText(t *testing.T) {
	t.Parallel()
	const fragment = "WvJrLtFb"
	tests := []struct {
		name  string
		cause error
		want  string
	}{
		{
			name:  "known refusal",
			cause: &pgconn.PgError{Code: "28P01", Message: `password authentication failed for user "` + fragment + `"`},
			want:  "connect to database: the server refused it with SQLSTATE 28P01: password authentication failed",
		},
		{
			name:  "other refusal",
			cause: &pgconn.PgError{Code: "42704", Message: `unrecognized configuration parameter "` + fragment + `"`},
			want:  "connect to database: the server refused it with SQLSTATE 42704",
		},
		{
			name:  "invalid SQLSTATE",
			cause: &pgconn.PgError{Code: fragment},
			want:  "connect to database: the connection failed",
		},
		{
			name:  "unresolved host",
			cause: fmt.Errorf("hostname resolving error: %w", &net.DNSError{Err: "no such host", Name: fragment, IsNotFound: true}),
			want:  "connect to database: a host name did not resolve",
		},
		{
			name:  "timeout",
			cause: fmt.Errorf("failed to connect to `user=%s`: %w", fragment, context.DeadlineExceeded),
			want:  "connect to database: it timed out",
		},
		{
			name:  "canceled",
			cause: fmt.Errorf("failed to connect to `database=%s`: %w", fragment, context.Canceled),
			want:  "connect to database: it was canceled",
		},
		{
			name: "refused",
			cause: &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1},
				Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)},
			want: "connect to database: the server refused the network connection",
		},
		{
			name:  "anything else",
			cause: errors.New("tls error: certificate is not valid for " + fragment),
			want:  "connect to database: the connection failed",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			err := newConnectFailure(test.cause)
			if err.Error() != test.want {
				t.Fatalf("Error() = %q, want %q", err.Error(), test.want)
			}
			if strings.Contains(err.Error(), fragment) {
				t.Fatalf("Error() repeats connection text: %q", err.Error())
			}
			if !errors.Is(err, test.cause) {
				t.Fatalf("errors.Is(%v, cause) = false", err)
			}
		})
	}
}

func TestRedact(t *testing.T) {
	t.Parallel()
	_, err := pgconn.Connect(t.Context(), "postgres://exampleuser@127.0.0.1:1/exampledb?connect_timeout=2")
	var connectErr *pgconn.ConnectError
	if !errors.As(err, &connectErr) {
		t.Fatalf("Connect() error = %v, want a *pgconn.ConnectError", err)
	}
	redacted := Redact(fmt.Errorf("list vehicles: %w", err))
	if text := redacted.Error(); strings.Contains(text, "exampleuser") || strings.Contains(text, "exampledb") ||
		strings.Contains(text, "127.0.0.1") {
		t.Fatalf("Redact() = %q, want no user, database, or host", text)
	}
	if !errors.Is(redacted, err) {
		t.Fatalf("Redact() lost its cause")
	}
	other := errors.New("syntax error")
	if got := Redact(other); !errors.Is(got, other) || got.Error() != other.Error() {
		t.Fatalf("Redact() changed an error that is not a connection failure")
	}
}

func TestDiagnose(t *testing.T) {
	t.Parallel()
	_, connectErr := pgconn.Connect(t.Context(), "postgres://exampleuser@127.0.0.1:1/exampledb?connect_timeout=2")
	for _, tc := range []struct {
		name         string
		err          error
		cause, state string
		unavailable  bool
	}{
		{"nil", nil, "", "", false},
		{"connect", fmt.Errorf("list vehicles: %w", connectErr), "connect_failed", "", true},
		{"redacted", Redact(connectErr), "connect_failed", "", true},
		{"deadline", fmt.Errorf("list vehicles: %w", context.DeadlineExceeded), "deadline_exceeded", "", true},
		{"closed", fmt.Errorf("list vehicles: %w", pgconn.ErrConnClosed), "connection_lost", "", true},
		{"reset", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}, "network_error", "", true},
		{"dropped", fmt.Errorf("list vehicles: %w", io.ErrUnexpectedEOF), "connection_lost", "", true},
		{"shutdown", &pgconn.PgError{Code: "57P01"}, "postgres", "57P01", true},
		{"server connection error", &pgconn.PgError{Code: "08006"}, "postgres", "08006", true},
		{"unique violation", &pgconn.PgError{Code: "23505"}, "postgres", "23505", false},
		{"invalid code", &pgconn.PgError{Code: "wrong", Message: "private"}, "postgres", "", false},
		{"long code", &pgconn.PgError{Code: "PRIVATE"}, "postgres", "", false},
		{"canceled", context.Canceled, "internal", "", false},
		{"fault", errors.New("scan vehicle: unexpected type"), "internal", "", false},
	} {
		want := Failure{Cause: tc.cause, SQLState: tc.state, Unavailable: tc.unavailable}
		if got := Diagnose(tc.err); got != want {
			t.Errorf("Diagnose(%s) = %+v, want %+v", tc.name, got, want)
		}
	}
}
