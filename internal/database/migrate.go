package database

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// ErrSchemaTooNew reports a database migrated by a newer Shadetree binary.
// Migrations only run forward, so an older binary must not use it.
var ErrSchemaTooNew = errors.New("database schema is newer than this binary")

// migrationLockID is the transaction-level advisory lock key that serializes
// migration runners sharing a database. Its bytes spell "shadetre".
const migrationLockID int64 = 0x7368616465747265

var migrationName = regexp.MustCompile(`^([0-9]{4})_[a-z0-9_]+\.sql$`)

// migration is one numbered SQL file.
type migration struct {
	version int
	name    string
	sql     string
}

// beginner starts transactions; *pgxpool.Pool satisfies it.
type beginner interface {
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// Migrate applies the embedded migrations that the database has not yet
// recorded, in order, each in its own transaction. Concurrent callers are
// serialized by an advisory lock. A database recorded at a newer version than
// the binary is refused with ErrSchemaTooNew, and one whose recorded history
// differs from the embedded files is refused as well.
func Migrate(ctx context.Context, db beginner, logger *slog.Logger) error {
	migrations, err := loadMigrations(embeddedMigrations)
	if err != nil {
		return err
	}
	return migrate(ctx, db, migrations, logger)
}

// loadMigrations reads migrations/NNNN_name.sql files and requires their
// versions to run 1, 2, 3, … without gaps or duplicates.
func loadMigrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	migrations := make([]migration, 0, len(entries))
	for _, entry := range entries {
		match := migrationName.FindStringSubmatch(entry.Name())
		if entry.IsDir() || match == nil {
			return nil, fmt.Errorf("migration %q: name must match NNNN_name.sql", entry.Name())
		}
		version, err := strconv.Atoi(match[1])
		if err != nil {
			return nil, fmt.Errorf("migration %q: parse version: %w", entry.Name(), err)
		}
		body, err := fs.ReadFile(fsys, path.Join("migrations", entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", entry.Name(), err)
		}
		migrations = append(migrations, migration{version: version, name: entry.Name(), sql: string(body)})
	}
	slices.SortFunc(migrations, func(a, b migration) int { return a.version - b.version })
	for i, m := range migrations {
		if m.version != i+1 {
			return nil, fmt.Errorf("migration %q: version %d is out of sequence, want %d", m.name, m.version, i+1)
		}
	}
	if len(migrations) == 0 {
		return nil, errors.New("read migrations: none found")
	}
	return migrations, nil
}

func migrate(ctx context.Context, db beginner, migrations []migration, logger *slog.Logger) error {
	recorded, err := prepareMigrations(ctx, db)
	if err != nil {
		return err
	}
	if err := checkHistory(recorded, migrations); err != nil {
		return err
	}
	for _, m := range migrations[len(recorded):] {
		applied, err := applyMigration(ctx, db, m)
		if err != nil {
			return err
		}
		if applied {
			logger.InfoContext(ctx, "migration applied", "version", m.version, "name", m.name)
		}
	}
	return nil
}

// checkHistory requires the recorded migrations to be a prefix of the
// embedded ones: the same versions, in order, under the same names.
func checkHistory(recorded, migrations []migration) error {
	if n := len(recorded); n > 0 && recorded[n-1].version > len(migrations) {
		return fmt.Errorf("%w: database is at version %d, binary knows %d",
			ErrSchemaTooNew, recorded[n-1].version, len(migrations))
	}
	for i, r := range recorded {
		if r.version != i+1 {
			return fmt.Errorf("schema_migrations is missing version %d", i+1)
		}
		if r.name != migrations[i].name {
			return fmt.Errorf("migration %d is recorded as %q, but this binary has %q",
				r.version, r.name, migrations[i].name)
		}
	}
	return nil
}

// prepareMigrations creates the version table if needed and returns the
// recorded migrations in version order, without their SQL.
func prepareMigrations(ctx context.Context, db beginner) ([]migration, error) {
	var recorded []migration
	err := inLockedTx(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			version integer PRIMARY KEY CHECK (version > 0),
			name text NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
			return fmt.Errorf("create schema_migrations: %w", err)
		}
		rows, err := tx.Query(ctx, `SELECT version, name FROM schema_migrations ORDER BY version`)
		if err != nil {
			return fmt.Errorf("read schema_migrations: %w", err)
		}
		recorded, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (migration, error) {
			var m migration
			err := row.Scan(&m.version, &m.name)
			return m, err
		})
		if err != nil {
			return fmt.Errorf("read schema_migrations: %w", err)
		}
		return nil
	})
	return recorded, err
}

// applyMigration runs one migration and records it, unless another runner
// recorded it while this one waited for the lock.
func applyMigration(ctx context.Context, db beginner, m migration) (bool, error) {
	applied := false
	err := inLockedTx(ctx, db, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, m.version).Scan(&exists); err != nil {
			return fmt.Errorf("check migration %s: %w", m.name, err)
		}
		if exists {
			return nil
		}
		// Without arguments, pgx uses the simple protocol, which accepts a
		// file of several statements.
		if _, err := tx.Exec(ctx, m.sql); err != nil {
			return fmt.Errorf("apply migration %s: %w", m.name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name); err != nil {
			return fmt.Errorf("record migration %s: %w", m.name, err)
		}
		applied = true
		return nil
	})
	return applied, err
}

// inLockedTx runs fn in a transaction holding the migration advisory lock,
// which PostgreSQL releases when the transaction ends. The transaction is READ
// COMMITTED whatever the server default, so a runner that waited for the lock
// sees what the previous holder committed.
func inLockedTx(ctx context.Context, db beginner, fn func(pgx.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin migration transaction: %w", err)
	}
	defer func() {
		// Roll back even when ctx is canceled; after a commit this is a no-op.
		rollbackErr := tx.Rollback(context.WithoutCancel(ctx))
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			err = errors.Join(err, fmt.Errorf("roll back migration transaction: %w", rollbackErr))
		}
	}()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLockID); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration transaction: %w", err)
	}
	return nil
}
