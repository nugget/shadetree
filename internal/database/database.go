// Package database opens Shadetree's PostgreSQL connection pool and applies
// the schema migrations embedded in the binary.
package database

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// errInvalidURL replaces pgx's parse error, which can echo a password from a
// malformed connection string.
var errInvalidURL = errors.New("parse database URL: invalid connection string")

// errAmbiguousURL reports a URL refused by ambiguousUserinfo.
var errAmbiguousURL = fmt.Errorf("%w: percent-encode /, ?, #, and @ in the user name and password, and write any other @ as %%40", errInvalidURL)

// defaultConnectTimeout bounds each new connection when the URL's
// connect_timeout is unset or 0 (libpq's "wait forever"), so an unreachable
// server fails startup promptly.
const defaultConnectTimeout = 10 * time.Second

// Open connects a pool to the database at url and verifies it with a ping.
// The caller closes the pool.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return open(ctx, url, nil)
}

// OpenReadOnly is Open for a database Shadetree only reads, such as an import
// source. Every transaction in the pool defaults to read-only, so an
// accidental write fails in PostgreSQL.
func OpenReadOnly(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return open(ctx, url, map[string]string{"default_transaction_read_only": "on"})
}

// open connects a pool, adding settings to each session's startup parameters
// over any the URL sets.
func open(ctx context.Context, url string, settings map[string]string) (*pgxpool.Pool, error) {
	if ambiguousUserinfo(url) {
		return nil, errAmbiguousURL
	}
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errInvalidURL
	}
	maps.Copy(config.ConnConfig.RuntimeParams, settings)
	if config.ConnConfig.ConnectTimeout == 0 {
		config.ConnConfig.ConnectTimeout = defaultConnectTimeout
	}
	if _, ok := config.ConnConfig.RuntimeParams["application_name"]; !ok {
		config.ConnConfig.RuntimeParams["application_name"] = "shadetree"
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

// querier runs a single-row query; *pgxpool.Pool and pgx.Tx satisfy it.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Identity names the database that db is connected to: its cluster's system
// identifier and the database name. Two connections report the same identity
// only when they reach the same database, whatever host names or ports they
// used. A physical replica shares its primary's identity.
func Identity(ctx context.Context, db querier) (string, error) {
	var system int64
	var name string
	if err := db.QueryRow(ctx, `SELECT system_identifier, current_database() FROM pg_control_system()`).Scan(&system, &name); err != nil {
		return "", fmt.Errorf("identify database: %w", err)
	}
	return fmt.Sprintf("%d/%s", system, name), nil
}
