// Package store reads and writes Shadetree's records in PostgreSQL for the
// web pages and the API, and reports whether the database answers for the
// health check.
//
// A [Store] wraps a connection pool. Its reads skip rows that have been
// soft-deleted, and return values in each vehicle's own units without
// converting them. Economy is not stored; callers compute it from the fills
// that [Store.Fills] returns, with [fuel.Compute].
//
// # Writes
//
// A Store writes vehicles, work records, registrations, attachments,
// readings, documents, and the site's settings. Each write checks its input in Go and returns a
// *[github.com/nugget/shadetree/internal/check.Error] for the first problem
// it finds. It runs in one transaction, records the acting user and the time
// on the row, and writes an event holding the record before and after the
// change, so nothing is lost to an edit. A deletion only marks the row
// deleted. Rows an importer wrote return [ErrReadOnly] instead of changing.
//
// Documents are only added, one for each file, and so are readings of a
// file. Nothing changes or deletes either, and no importer writes them. The
// store records each file's digest and never reads the file store: a caller
// commits a file there before it creates the document, attachment, or
// reading that names it, or saves the settings that name it as the logo.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/vehicle"
)

// ErrNotFound is returned, unwrapped, by [Store.Vehicle] for a vehicle that
// does not exist or has been deleted. Test for it with [errors.Is].
var ErrNotFound = errors.New("not found")

// Store reads from and writes to a Shadetree database. It holds no state
// beyond its pool, so it is safe for concurrent use. Its errors never carry
// the connection string's user, database, or host; see [database.Redact].
type Store struct {
	db *pgxpool.Pool
}

// New returns a Store that reads and writes through db, which must be
// non-nil and already migrated. The caller keeps ownership of db and closes
// it after the Store is no longer used.
func New(db *pgxpool.Pool) *Store { return &Store{db: db} }

// Ping reports whether the database answers, by pinging it over a pooled
// connection. It returns nil when it does, and otherwise an error wrapped with
// "ping Shadetree database", which also matches ctx's error once ctx is done.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.db.Ping(ctx); err != nil {
		return fmt.Errorf("ping Shadetree database: %w", database.Redact(err))
	}
	return nil
}

// Vehicles returns every vehicle that has not been deleted, ordered by name
// ignoring case, then by ID. It returns an empty slice, not nil, when there
// are none.
func (s *Store) Vehicles(ctx context.Context) ([]vehicle.Vehicle, error) {
	rows, err := s.db.Query(ctx, `SELECT `+vehicleColumns+`
		FROM vehicles WHERE deleted_at IS NULL ORDER BY lower(name), id`)
	if err != nil {
		return nil, fmt.Errorf("list vehicles: %w", database.Redact(err))
	}
	vehicles, err := pgx.CollectRows(rows, scanVehicle)
	if err != nil {
		return nil, fmt.Errorf("list vehicles: %w", database.Redact(err))
	}
	return vehicles, nil
}

// Vehicle returns the vehicle with the given ID. It returns [ErrNotFound] if
// no such vehicle exists or it has been deleted, and a wrapped error if the
// query fails.
func (s *Store) Vehicle(ctx context.Context, id int64) (vehicle.Vehicle, error) {
	v, err := readVehicle(ctx, s.db, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return vehicle.Vehicle{}, fmt.Errorf("read vehicle %d: %w", id, err)
	}
	return v, err
}

// readVehicle returns vehicle id, or [ErrNotFound] when it does not exist or
// has been deleted. Its other errors are redacted and carry no context of
// their own.
func readVehicle(ctx context.Context, q querier, id int64) (vehicle.Vehicle, error) {
	rows, err := q.Query(ctx, `SELECT `+vehicleColumns+` FROM vehicles WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return vehicle.Vehicle{}, database.Redact(err)
	}
	v, err := pgx.CollectExactlyOneRow(rows, scanVehicle)
	if errors.Is(err, pgx.ErrNoRows) {
		return vehicle.Vehicle{}, ErrNotFound
	}
	if err != nil {
		return vehicle.Vehicle{}, database.Redact(err)
	}
	return v, nil
}

// vehicleColumns are the columns scanVehicle reads, in its order.
const vehicleColumns = `id, name, model_year, make, model, vin, plate, distance_unit, volume_unit,
	in_service_on, acquired_on, acquired_odometer, retired_on, details, notes, import_source, created_at, updated_at`

func scanVehicle(row pgx.CollectableRow) (vehicle.Vehicle, error) {
	var v vehicle.Vehicle
	err := row.Scan(&v.ID, &v.Name, &v.ModelYear, &v.Make, &v.Model, &v.VIN, &v.Plate, &v.DistanceUnit, &v.VolumeUnit,
		&v.InServiceOn, &v.AcquiredOn, &v.AcquiredOdometer, &v.RetiredOn, &v.Details, &v.Notes, &v.ImportSource,
		&v.CreatedAt, &v.UpdatedAt)
	return v, err
}
