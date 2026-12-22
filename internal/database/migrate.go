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
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// ErrSchemaTooNew reports a database migrated by a newer Shadetree binary.
// Migrations only run forward, so an older binary must not use it. [Migrate]
// returns it wrapped with both versions; test for it with [errors.Is].
var ErrSchemaTooNew = errors.New("database schema is newer than this binary")

// migrationLockID is the transaction-level advisory lock key that serializes
// migration runners sharing a database. Its bytes spell "shadetre".
const migrationLockID int64 = 0x7368616465747265

// rollbackTimeout bounds the rollback that inLockedTx runs after a failure.
// That rollback ignores the caller's cancellation, so a canceled run still
// ends its transaction and releases the lock, but a server that stops
// answering must not hold Migrate open forever. A rollback that does not
// finish in time leaves the connection broken, and PostgreSQL ends the
// transaction when the connection closes.
const rollbackTimeout = 5 * time.Second

// migrationName matches a migration file name and captures its version.
var migrationName = regexp.MustCompile(`^([0-9]{4})_[a-z0-9_]+\.sql$`)

// migration is one numbered SQL file.
type migration struct {
	version int
	// name is the file name, recorded in schema_migrations and compared on
	// every run, so renaming an applied file makes Migrate refuse the database.
	name string
	sql  string
}

// beginner starts transactions; *pgxpool.Pool and *pgx.Conn satisfy it.
type beginner interface {
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// Migrate applies the embedded migrations that db has not yet recorded, in
// version order. Each step uses [SetLocalOwner]. Access grants in the SQL
// target the original login. Reuse that login for every upgrade. An up-to-date
// database applies nothing. db may be a *pgxpool.Pool or a *pgx.Conn.
// Every call runs CREATE TABLE IF NOT EXISTS schema_migrations, so
// even an up-to-date database fails on a read-only connection, such as one
// from [OpenReadOnly]. The first migration requires a fresh public
// schema. Legacy databases have a different first migration and are refused.
//
// Each file runs in its own READ COMMITTED transaction together with its
// schema_migrations row, under a transaction-level advisory lock, so
// concurrent callers on the same database (other processes included) apply
// each file exactly once. If a file fails, its transaction rolls back and
// Migrate returns an error naming the file; files applied before it stay
// committed. Migrate logs "migration applied" at Info level, with version and
// name, for each file it applies. A nil logger is refused with an error before
// Migrate touches db.
//
// Before each step Migrate checks the recorded history under the lock. A
// database recorded at a newer version than the binary knows is refused with a
// wrapped [ErrSchemaTooNew]. A history with a missing version, or a recorded
// file name that differs from the embedded one, is refused with an error that
// is not a sentinel. Waiting for the lock or for SQL ends when ctx does; the
// rollback after a failure ignores ctx's cancellation but gives up after 5
// seconds. A failure to open a pool connection is reported as [Redact]
// reports it, without the user, database, or host, after the step that
// failed; [errors.Is] and [errors.As] still reach pgx's error.
func Migrate(ctx context.Context, db beginner, logger *slog.Logger) error {
	if logger == nil {
		return errors.New("migrate database: logger is nil")
	}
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

// migrate is Migrate over a given migration list, which tests supply.
func migrate(ctx context.Context, db beginner, migrations []migration, logger *slog.Logger) error {
	for {
		applied, err := applyNext(ctx, db, migrations)
		if err != nil {
			return err
		}
		if applied == nil {
			return nil
		}
		logger.InfoContext(ctx, "migration applied", "version", applied.version, "name", applied.name)
	}
}

// applyNext applies the first migration the database has not recorded and
// returns it, or returns nil when none is pending. It reads and checks the
// recorded history under the lock on every call, so it acts on what any other
// runner committed while this one waited.
func applyNext(ctx context.Context, db beginner, migrations []migration) (*migration, error) {
	var applied *migration
	err := inLockedTx(ctx, db, func(tx pgx.Tx) error {
		if err := SetLocalOwner(ctx, tx); err != nil {
			return err
		}
		recorded, err := readHistory(ctx, tx)
		if err != nil {
			return err
		}
		if err := checkHistory(recorded, migrations); err != nil {
			return err
		}
		if len(recorded) == len(migrations) {
			return nil
		}
		next := migrations[len(recorded)]
		// Without arguments, pgx uses the simple protocol, which accepts a
		// file of several statements.
		if _, err := tx.Exec(ctx, next.sql); err != nil {
			return fmt.Errorf("apply migration %s: %w", next.name, Redact(err))
		}
		if _, err := tx.Exec(ctx, `INSERT INTO public.schema_migrations (version, name) VALUES ($1, $2)`, next.version, next.name); err != nil {
			return fmt.Errorf("record migration %s: %w", next.name, Redact(err))
		}
		applied = &next
		return nil
	})
	return applied, err
}

// readHistory creates the version table if needed and returns the recorded
// migrations in version order, without their SQL. It runs under the migration
// lock because concurrent CREATE TABLE IF NOT EXISTS statements can still
// collide in PostgreSQL's catalogs.
func readHistory(ctx context.Context, tx pgx.Tx) ([]migration, error) {
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS public.schema_migrations (
		version integer PRIMARY KEY CHECK (version > 0),
		name text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return nil, fmt.Errorf("create schema_migrations: %w", Redact(err))
	}
	rows, err := tx.Query(ctx, `SELECT version, name FROM public.schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", Redact(err))
	}
	recorded, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (migration, error) {
		var m migration
		err := row.Scan(&m.version, &m.name)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", Redact(err))
	}
	return recorded, nil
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

// inLockedTx runs fn in a transaction holding the migration advisory lock,
// which PostgreSQL releases when the transaction ends. The transaction is READ
// COMMITTED whatever the server default, so a runner that waited for the lock
// sees what the previous holder committed. Errors that can stem from opening a
// connection pass through Redact.
func inLockedTx(ctx context.Context, db beginner, fn func(pgx.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin migration transaction: %w", Redact(err))
	}
	defer func() {
		// Roll back even when ctx is canceled; after a commit this is a no-op.
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		rollbackErr := tx.Rollback(rollbackCtx)
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			err = errors.Join(err, fmt.Errorf("roll back migration transaction: %w", rollbackErr))
		}
	}()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLockID); err != nil {
		return fmt.Errorf("acquire migration lock: %w", Redact(err))
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration transaction: %w", Redact(err))
	}
	return nil
}
