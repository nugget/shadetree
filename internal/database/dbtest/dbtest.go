// Package dbtest gives each integration test its own PostgreSQL database on
// the server started by `just db-up`, or on the server that [URLEnv] names.
// Tests fail, rather than skip, when that server is unreachable.
//
// [NewPool] is the usual entry point: it returns a pool to a freshly migrated
// database. [NewDatabase] returns the URL of an empty database instead, for
// tests that build their own schema, such as an import source, or that open it
// through [database.Open] or [database.OpenReadOnly] themselves. [OpenPool] and
// [WithSetting] open and adjust those URLs.
//
// Setup helpers report failures with t.Fatal and register cleanup with
// t.Cleanup. Call them from the test's own goroutine. Each [NewDatabase] or
// [NewPool] call creates a separate, randomly named database.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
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

// URLEnv names the variable holding an administrative postgres:// URL for the
// test server. When it is unset or empty, dbtest uses the `just db-up` server on
// 127.0.0.1:55432. Its role must be able to create databases, and the test
// databases are owned by and connect as that role.
const URLEnv = "SHADETREE_TEST_DATABASE_URL"

// defaultURL matches the loopback-only development server that `just db-up`
// starts; its fixed password is not a deployment secret.
const defaultURL = "postgres://shadetree:shadetree@127.0.0.1:55432/postgres?sslmode=disable" //nolint:gosec // G101: development server credentials

// cleanupTimeout bounds closing admin connections and dropping test
// databases. Cleanups run after t.Context is canceled, so that work needs a
// context of its own.
const cleanupTimeout = 30 * time.Second

// testPoolMaxConns bounds each test's pool; pgxpool otherwise opens up to the
// greater of four connections or one per CPU.
const testPoolMaxConns = "4"

// NewDatabase creates an empty database for the test, without Shadetree's
// migrations, and returns its connection URL. The URL is the administrative URL
// with its path changed to the new database and any dbname or database query
// parameter removed, so it carries the same role, password, and other query
// parameters; do not log it. When the test ends, the database is dropped WITH
// (FORCE), which terminates any connection still open to it, and a failed drop
// is reported with t.Errorf.
func NewDatabase(t testing.TB) string {
	t.Helper()
	return newDatabase(t, "", testCleanup(t))
}

func newDatabase(t testing.TB, options string, cleanup func(func() error)) string {
	t.Helper()
	adminURL, adminConfig := admin(t)
	name := "shadetree_test_" + randomSuffix(t)

	conn := connect(t.Context(), t, adminConfig)
	defer closeConn(t, conn)
	if _, err := conn.Exec(t.Context(), "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+options); err != nil {
		t.Fatalf("create test database: %v", database.Redact(err))
	}
	cleanup(func() error {
		return drop(adminConfig, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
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

// NewPool creates a database for the test, applies [database.Migrate] to it,
// and returns a pool as [OpenPool] does. The pool is closed before the
// database is dropped.
func NewPool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool := OpenPool(t, NewDatabase(t))
	if err := database.Migrate(t.Context(), pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

// OpenPool opens a pool to url with [database.Open] and closes it when the
// test ends. url must be a URL, not a keyword/value string. Unless it sets
// pool_max_conns, the pool is capped at four connections so parallel tests
// stay within the server's max_connections.
// url is usually one that [NewDatabase] returned; a pool opened on it is closed
// before that database is dropped, because cleanups run in reverse order.
func OpenPool(t testing.TB, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := database.Open(t.Context(), capPool(t, url))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// WithSetting returns raw with the query parameter name=value appended,
// percent-encoded the way pgx decodes it ("+" is not read as a space). pgx
// passes a parameter it does not recognize to the server as a session setting,
// so this sets, for example, default_transaction_isolation for every
// connection. WithSetting does not remove an earlier parameter with the same
// name; pgx uses the last one, so the appended value wins. It fails the test,
// without repeating raw, if raw is not a URL.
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
// hold a password; pgx's own parse errors may echo it. The scheme must be
// exactly postgres:// or postgresql:// at the start, as [database.Open]
// requires: pgx parses anything else, such as POSTGRES://, as keyword/value
// pairs and would send its text before the first "=", password included, as a
// session setting name to the host that the PG* variables or pgx's defaults
// name.
func admin(t testing.TB) (*url.URL, *pgx.ConnConfig) {
	t.Helper()
	raw := os.Getenv(URLEnv)
	if raw == "" {
		raw = defaultURL
	}
	parsed, err := url.Parse(raw)
	lowercaseScheme := strings.HasPrefix(raw, "postgres://") || strings.HasPrefix(raw, "postgresql://")
	if err != nil || !lowercaseScheme || parsed.Host == "" {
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

// connect opens an admin connection. Its failure message passes pgx's error
// through [database.Redact], which keeps the admin role, database, and hosts,
// and so any mis-encoded part of the URLEnv password, out of test logs.
func connect(ctx context.Context, t testing.TB, config *pgx.ConnConfig) *pgx.Conn {
	t.Helper()
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatalf("connect to test PostgreSQL (run `just db-up` or set %s): %v", URLEnv, database.Redact(err))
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

func testCleanup(t testing.TB) func(func() error) {
	return func(f func() error) {
		t.Cleanup(func() {
			if err := f(); err != nil {
				t.Error(err)
			}
		})
	}
}

// A template can outlive the test that first needed it.
func drop(config *pgx.ConnConfig, query string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return fmt.Errorf("connect for test cleanup: %w", database.Redact(err))
	}
	_, err = conn.Exec(ctx, query)
	if err = errors.Join(err, conn.Close(ctx)); err != nil {
		return fmt.Errorf("drop test resources: %w", database.Redact(err))
	}
	return nil
}
