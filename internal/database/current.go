package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrSchemaBehind reports a database that does not yet have every migration
// embedded in this binary. [RequireCurrent] returns it wrapped with both
// versions; test for it with [errors.Is].
var ErrSchemaBehind = errors.New("database schema is older than this binary")

// rowsQuerier runs a query; *pgxpool.Pool, *pgx.Conn, and pgx.Tx satisfy it.
type rowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// undefinedTable is PostgreSQL's SQLSTATE for a missing table.
const undefinedTable = "42P01"

// RequireCurrent checks, without changing anything, that db has exactly the
// migrations embedded in this binary: the same files, all of them applied.
// It returns nil when it does. It returns an error wrapping [ErrSchemaBehind]
// when migrations are pending, including on a database that was never
// migrated, and one wrapping [ErrSchemaTooNew] when a newer binary migrated
// db. A recorded history that does not match the embedded files, or a failed
// query, is another error; query failures pass through [Redact].
//
// Commands that change records but must never migrate call it instead of
// [Migrate]. An administrative command run from a newer checkout against a
// deployed database would otherwise migrate it ahead of the server that uses
// it.
func RequireCurrent(ctx context.Context, db rowsQuerier) error {
	migrations, err := loadMigrations(embeddedMigrations)
	if err != nil {
		return err
	}
	recorded, err := readRecorded(ctx, db)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == undefinedTable {
			return fmt.Errorf("%w: the database has no migrations; start serve once to apply them", ErrSchemaBehind)
		}
		return fmt.Errorf("read schema_migrations: %w", Redact(err))
	}
	if err := checkHistory(recorded, migrations); err != nil {
		return err
	}
	if len(recorded) < len(migrations) {
		return fmt.Errorf("%w: the database is at version %d and this binary expects %d; deploy this version so serve migrates it first",
			ErrSchemaBehind, len(recorded), len(migrations))
	}
	return nil
}

// readRecorded returns the recorded migrations in version order, without
// their SQL, and without creating schema_migrations if it is missing.
func readRecorded(ctx context.Context, db rowsQuerier) ([]migration, error) {
	rows, err := db.Query(ctx, `SELECT version, name FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (migration, error) {
		var m migration
		err := row.Scan(&m.version, &m.name)
		return m, err
	})
}
