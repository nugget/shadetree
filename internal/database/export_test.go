package database

import (
	"context"
	"log/slog"
)

// Test hooks for the external database_test package, which cannot import
// dbtest from inside package database without an import cycle.

// Migration exposes migration to tests.
type Migration = migration

// ErrInvalidURL exposes errInvalidURL to tests.
var ErrInvalidURL = errInvalidURL

// NewMigration builds a migration for tests.
func NewMigration(version int, name, sql string) Migration {
	return migration{version: version, name: name, sql: sql}
}

// Version reports a migration's version.
func (m migration) Version() int { return m.version }

// LoadMigrations exposes loadMigrations to tests.
var LoadMigrations = loadMigrations

// EmbeddedMigrations exposes the embedded migration files to tests.
var EmbeddedMigrations = embeddedMigrations

// RunMigrations exposes migrate to tests.
func RunMigrations(ctx context.Context, db beginner, migrations []Migration, logger *slog.Logger) error {
	return migrate(ctx, db, migrations, logger)
}
