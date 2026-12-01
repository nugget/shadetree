// Package database opens Shadetree's PostgreSQL connection pools and applies
// the schema migrations embedded in the binary.
//
// A command opens the Shadetree database with [Open], applies pending
// migrations with [Migrate], and then hands the pool to the packages that read
// and write it. An importer opens its source database with [OpenReadOnly] and
// can compare [Identity] values to refuse a source that is the Shadetree
// database itself.
//
// # Migrations
//
// Migrations are the files migrations/NNNN_name.sql, numbered from 0001 without
// gaps and embedded at build time. [Migrate] runs each file inside a
// transaction, so a file must not begin or end transactions itself or use
// statements PostgreSQL refuses in one, such as CREATE INDEX CONCURRENTLY.
// Migrations only run forward: the database records each applied file in its
// schema_migrations table, and [Migrate] refuses a database whose history the
// binary does not recognize, including one migrated by a newer binary
// ([ErrSchemaTooNew]).
//
// # Connection errors
//
// pgx builds connection error text from the connection string's user,
// database, and hosts, and a password that is quoted or percent-encoded wrongly
// can end up in any of them. [Open] and [OpenReadOnly] never repeat that text or
// the connection string. A connection failure that happens later, when a pool
// opens a new connection, surfaces through whatever query triggered it, so
// callers should pass query errors through [Redact] before wrapping them.
// [Migrate] and [Identity] redact their own errors this way.
package database

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// errInvalidURL replaces pgx's parse error, which can echo a password from a
// malformed connection string.
var errInvalidURL = errors.New("parse database URL: invalid connection string")

// errAmbiguousURL reports a URL refused by ambiguousUserinfo.
var errAmbiguousURL = fmt.Errorf("%w: percent-encode /, ?, #, and @ in the user name and password, and write any other @ as %%40", errInvalidURL)

// errSettingName reports a connection string refused by
// [invalidSettingName].
var errSettingName = fmt.Errorf("%w: a setting name is not a PostgreSQL parameter name; write a URL's scheme as postgres:// or postgresql://, in lowercase, at the very start", errInvalidURL)

// settingName matches a PostgreSQL configuration parameter name, including a
// custom one such as "prefix.name".
var settingName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)

// defaultConnectTimeout bounds each new connection when neither the URL nor
// PGCONNECT_TIMEOUT sets a nonzero connect_timeout (0 is libpq's "wait
// forever"), so an unreachable server fails startup promptly.
const defaultConnectTimeout = 10 * time.Second

// Open connects a pool to the database that url names and pings it once, so an
// unreachable server or a refused login fails here rather than at first use.
// The caller owns the returned pool and must close it.
//
// url is a PostgreSQL connection URL or keyword/value string as pgx accepts
// it; settings it omits fall back, as in libpq, to the PG* environment
// variables (such as PGHOST and PGPASSWORD) and then to pgx's defaults.
// pgxpool reads pool_* parameters such as pool_max_conns, and pgx sends
// parameters it does not recognize to the server as session settings. A URL
// must percent-encode "/", "?", "#", and "@" in its user name and password,
// and any other "@" as %40. A postgres:// or postgresql:// URL with more than
// one raw "@", or with an "@" after its first "/", "?", or "#", is refused
// before parsing, because pgx would otherwise move part of the password into
// the host list, database name, or query. A connection string is also refused
// when it would send a session setting whose name is not a PostgreSQL
// parameter name. That catches a URL whose scheme is not written exactly
// postgres:// or postgresql:// at the start, such as POSTGRES://, postgre://,
// or one after leading spaces: pgx would read it as a keyword/value string and
// send its text before the first "=", password included, as the name of a
// session setting to the host that the PG* variables or pgx's defaults name.
//
// Unless url or PGCONNECT_TIMEOUT sets a nonzero connect_timeout, connecting
// to each host times out after 10 seconds; libpq's 0 would wait forever.
// Unless url or PGAPPNAME sets application_name, it is "shadetree". Every
// timestamptz scans as a time.Time in UTC.
//
// An invalid url fails with an error that does not repeat it. A failed ping
// closes the pool and returns an error that states only the cause, such as a
// timeout or an SQLSTATE code, without the user, database, or host;
// [errors.Is] and [errors.As] still reach pgx's error.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return open(ctx, url, nil)
}

// OpenReadOnly is [Open] for a database Shadetree only reads, such as an import
// source. It sets default_transaction_read_only for every session, overriding
// the URL, so an accidental write fails in PostgreSQL with SQLSTATE 25006
// (read_only_sql_transaction). The setting guards against mistakes, not
// against SQL that deliberately starts a READ WRITE transaction or changes it.
func OpenReadOnly(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return open(ctx, url, map[string]string{"default_transaction_read_only": "on"})
}

// open connects a pool, adding settings to each session's startup parameters
// over any the URL sets. Neither parse failure returns pgx's error, which can
// quote the connection string.
func open(ctx context.Context, url string, settings map[string]string) (*pgxpool.Pool, error) {
	if ambiguousUserinfo(url) {
		return nil, errAmbiguousURL
	}
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errInvalidURL
	}
	if invalidSettingName(config.ConnConfig.RuntimeParams) {
		return nil, errSettingName
	}
	maps.Copy(config.ConnConfig.RuntimeParams, settings)
	if config.ConnConfig.ConnectTimeout == 0 {
		config.ConnConfig.ConnectTimeout = defaultConnectTimeout
	}
	if _, ok := config.ConnConfig.RuntimeParams["application_name"]; !ok {
		config.ConnConfig.RuntimeParams["application_name"] = "shadetree"
	}
	// Instants scan in UTC on every host, so API bodies and change events
	// read the same wherever Shadetree runs. Pages convert to the garage's
	// timezone when they show a time.
	config.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
		conn.TypeMap().RegisterType(&pgtype.Type{Name: "timestamptz", OID: pgtype.TimestamptzOID,
			Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC}})
		return nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, newConnectFailure(err)
	}
	return pool, nil
}

// invalidSettingName reports a setting whose name is not shaped like a
// PostgreSQL parameter name. pgx recognizes a URL only by its exact lowercase
// postgres:// or postgresql:// prefix and parses anything else as keyword/value
// pairs, sending each keyword it does not know to the server as a session
// setting. So any misspelled URL with a query, such as POSTGRES://, postgre://,
// or one after leading spaces, parses without error, and its text before the
// first "=", password included, becomes a setting name sent to whatever host
// the PG* variables or pgx's defaults name. That text always holds a ":" or "/",
// which no parameter name can.
func invalidSettingName(params map[string]string) bool {
	for name := range params {
		if !settingName.MatchString(name) {
			return true
		}
	}
	return false
}

// ambiguousUserinfo reports a postgres:// URL with more than one raw "@", or
// one after its first "/", "?", or "#". pgx, like libpq, ends the user
// information at the first "@" before the first "/". So an unescaped "/", "?",
// "#", or "@" in a user name or password moves the rest of the password into
// the host list, database name, or query, where a DNS lookup or the server
// would see it. A valid URL percent-encodes those characters, and any other
// "@", for example as %40.
func ambiguousUserinfo(url string) bool {
	rest, ok := strings.CutPrefix(url, "postgres://")
	if !ok {
		if rest, ok = strings.CutPrefix(url, "postgresql://"); !ok {
			return false
		}
	}
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	return strings.Count(rest, "@") > 1 || strings.Contains(rest[end:], "@")
}

// querier runs a single-row query; *pgxpool.Pool, *pgx.Conn, and pgx.Tx
// satisfy it.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Identity names the database that db is connected to, for comparison with
// another Identity result. db may be a *pgxpool.Pool, a *pgx.Conn, or a pgx.Tx.
// The value combines the cluster's system identifier and the database name, so
// two connections report the same identity only when they reach the same
// database, whatever host names or ports they used. A physical replica shares
// its primary's identity. Treat the value as opaque; it is not a connection
// string.
//
// Identity reads pg_control_system(), which a role with only PostgreSQL's
// default privileges may call, and does not write. A failure to open a pool
// connection is reported as [Redact] reports it, without the user, database,
// or host.
func Identity(ctx context.Context, db querier) (string, error) {
	var system int64
	var name string
	if err := db.QueryRow(ctx, `SELECT system_identifier, current_database() FROM pg_control_system()`).Scan(&system, &name); err != nil {
		return "", fmt.Errorf("identify database: %w", Redact(err))
	}
	return fmt.Sprintf("%d/%s", system, name), nil
}
