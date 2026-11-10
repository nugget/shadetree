// Package database opens Shadetree's PostgreSQL connection pool and applies
// the schema migrations embedded in the binary.
package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// errInvalidURL replaces pgx's parse error, which can echo a password from a
// malformed connection string.
var errInvalidURL = errors.New("parse database URL: invalid connection string")

// defaultConnectTimeout bounds each new connection when the URL's
// connect_timeout is unset or 0 (libpq's "wait forever"), so an unreachable
// server fails startup promptly.
const defaultConnectTimeout = 10 * time.Second

// Open connects a pool to the database at url and verifies it with a ping.
// The caller closes the pool.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errInvalidURL
	}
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
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return pool, nil
}
