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

func TestUnavailable(t *testing.T) {
	t.Parallel()
	_, connectErr := pgconn.Connect(t.Context(), "postgres://exampleuser@127.0.0.1:1/exampledb?connect_timeout=2")
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "a failed connection", err: fmt.Errorf("list vehicles: %w", connectErr), want: true},
		{name: "a redacted connection failure", err: Redact(connectErr), want: true},
		{name: "a passed deadline", err: fmt.Errorf("list vehicles: %w", context.DeadlineExceeded), want: true},
		{name: "a closed connection", err: fmt.Errorf("list vehicles: %w", pgconn.ErrConnClosed), want: true},
		{name: "a reset connection", err: &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}, want: true},
		{name: "a dropped connection", err: fmt.Errorf("list vehicles: %w", io.ErrUnexpectedEOF), want: true},
		{name: "a server shutting down", err: &pgconn.PgError{Code: "57P01"}, want: true},
		{name: "a connection failure the server reports", err: &pgconn.PgError{Code: "08006"}, want: true},
		{name: "a unique violation", err: &pgconn.PgError{Code: "23505"}, want: false},
		{name: "a canceled request", err: context.Canceled, want: false},
		{name: "a fault", err: errors.New("scan vehicle: unexpected type"), want: false},
	}
	for _, test := range tests {
		if got := Unavailable(test.err); got != test.want {
			t.Errorf("Unavailable(%s) = %t, want %t", test.name, got, test.want)
		}
	}
}
