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
	"strings"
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
	adminURL, adminConfig := admin(t)
	name := "shadetree_test_" + randomSuffix(t)

	conn := connect(t.Context(), t, adminConfig)
	defer closeConn(t, conn)
	if _, err := conn.Exec(t.Context(), "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		// t.Fatal here would hide the reason when the test has subtests.
		ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		conn, err := pgx.ConnectConfig(ctx, adminConfig)
		if err != nil {
			t.Errorf("drop test database %s: connect: %v", name, err)
			return
		}
		defer closeConn(t, conn)
		if _, err := conn.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database %s: %v", name, err)
		}
	})

	return testDatabaseURL(adminURL, name)
}

// testDatabaseURL points the admin URL at database name. It drops any dbname
// or database query parameter, which pgx would otherwise prefer over the path,
// and keeps every other parameter exactly as written.
func testDatabaseURL(admin *url.URL, name string) string {
	target := *admin
	target.Path = "/" + name
	target.RawPath = ""
	var kept []string
	for pair := range strings.SplitSeq(admin.RawQuery, "&") {
		key, _, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(key); err == nil {
			key = decoded
		}
		if pair == "" || key == "dbname" || key == "database" {
			continue
		}
		kept = append(kept, pair)
	}
	target.RawQuery = strings.Join(kept, "&")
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

// WithSetting returns url with the query parameter name=value appended,
// percent-encoded the way pgx decodes it ("+" is not read as a space).
func WithSetting(t testing.TB, raw, name, value string) string {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("test database URL is not a URL")
	}
	separator := "?"
	if parsed.RawQuery != "" {
		separator = "&"
	}
	return raw + separator + url.QueryEscape(name) + "=" + strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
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
	return WithSetting(t, raw, "pool_max_conns", testPoolMaxConns)
}

// admin returns the administrative URL from URLEnv, or the db-up default, and
// its pgx configuration. Neither failure message repeats the URL, which can
// hold a password; pgx's own parse errors may echo it.
func admin(t testing.TB) (*url.URL, *pgx.ConnConfig) {
	t.Helper()
	raw := os.Getenv(URLEnv)
	if raw == "" {
		raw = defaultURL
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		t.Fatalf("%s must be a postgres:// URL", URLEnv)
	}
	// pgxpool consumes pool_* options that the server would reject as
	// startup parameters.
	config, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatalf("%s is not a valid PostgreSQL connection URL", URLEnv)
	}
	return parsed, config.ConnConfig
}

func connect(ctx context.Context, t testing.TB, config *pgx.ConnConfig) *pgx.Conn {
	t.Helper()
	conn, err := pgx.ConnectConfig(ctx, config)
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
