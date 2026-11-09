// Package dbtest gives each integration test its own PostgreSQL database on
// the server started by `just db-up`. Tests fail, rather than skip, when that
// server is unreachable.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
)

// URLEnv names the variable holding an administrative connection URL for the
// test server. Tests create and drop databases through it.
const URLEnv = "SHADETREE_TEST_DATABASE_URL"

// defaultURL matches the loopback-only development server that `just db-up`
// starts; its fixed password is not a deployment secret.
const defaultURL = "postgres://shadetree:shadetree@127.0.0.1:55432/postgres?sslmode=disable" //nolint:gosec // G101: development server credentials

const cleanupTimeout = 30 * time.Second

// testPoolMaxConns bounds each test's pool; pgxpool otherwise opens up to one
// connection per CPU.
const testPoolMaxConns = "4"

// NewDatabase creates an empty database for the test, drops it when the test
// ends, and returns its connection URL.
func NewDatabase(t testing.TB) string {
	t.Helper()
	admin := adminURL(t)
	name := "shadetree_test_" + randomSuffix(t)

	conn := connect(t.Context(), t, admin.String())
	defer closeConn(t, conn)
	if _, err := conn.Exec(t.Context(), "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		// t.Fatal here would hide the reason when the test has subtests.
		ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		conn, err := pgx.Connect(ctx, admin.String())
		if err != nil {
			t.Errorf("drop test database %s: connect: %v", name, err)
			return
		}
		defer closeConn(t, conn)
		if _, err := conn.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database %s: %v", name, err)
		}
	})

	target := *admin
	target.Path = "/" + name
	return target.String()
}

// NewPool creates a migrated database for the test and returns a pool that is
// closed before the database is dropped.
func NewPool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool := OpenPool(t, NewDatabase(t))
	if err := database.Migrate(t.Context(), pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

// OpenPool opens a pool to url and closes it when the test ends. Unless url
// sets pool_max_conns, the pool is capped at testPoolMaxConns connections so
// parallel tests stay within the server's max_connections.
func OpenPool(t testing.TB, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := database.Open(t.Context(), capPool(t, url))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func capPool(t testing.TB, raw string) string {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("test database URL is not a URL")
	}
	if parsed.Query().Has("pool_max_conns") {
		return raw
	}
	// Append rather than re-encode: pgx does not read "+" as a space.
	separator := "?"
	if parsed.RawQuery != "" {
		separator = "&"
	}
	return raw + separator + "pool_max_conns=" + testPoolMaxConns
}

func adminURL(t testing.TB) *url.URL {
	t.Helper()
	raw := os.Getenv(URLEnv)
	if raw == "" {
		raw = defaultURL
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		t.Fatalf("%s must be a postgres:// URL", URLEnv)
	}
	return parsed
}

func connect(ctx context.Context, t testing.TB, url string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect to test PostgreSQL (run `just db-up` or set %s): %v", URLEnv, err)
	}
	return conn
}

func closeConn(t testing.TB, conn *pgx.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if err := conn.Close(ctx); err != nil {
		t.Errorf("close test connection: %v", err)
	}
}

func randomSuffix(t testing.TB) string {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("generate test database name: %v", err)
	}
	return hex.EncodeToString(b[:])
}
