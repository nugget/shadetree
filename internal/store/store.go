// Package store reads and writes Shadetree's records in PostgreSQL for the
// web pages and the API, and reports whether the database answers for the
// health check.
//
// A [Store] wraps a connection pool. Its reads skip rows that have been
// soft-deleted, and return values in each vehicle's own units without
// converting them. Economy is not stored; callers compute it from [Fill]
// values with package fuel.
//
// # Writes
//
// A Store writes vehicles and work records. Each write checks its input in
// Go and returns a *[github.com/nugget/shadetree/internal/check.Error] for
// the first problem it finds. It runs in one transaction, records the acting
// user and the time on the row, and writes an event holding the record before
// and after the change, so nothing is lost to an edit. A deletion only marks
// the row deleted. Rows an importer wrote return [ErrReadOnly] instead of
// changing.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/fuel"
)

// ErrNotFound is returned, unwrapped, by [Store.Vehicle] for a vehicle that
// does not exist or has been deleted. Test for it with [errors.Is].
var ErrNotFound = errors.New("not found")

// Vehicle is a vehicle, the units its readings are recorded in, and what is
// known of its identity and history. Its JSON form, with snake_case keys, is
// what change events record.
type Vehicle struct {
	// ID is the vehicle's database identity. Imports upsert vehicles, so it
	// survives re-runs.
	ID int64 `json:"id"`
	// Name is non-empty and not only white space.
	Name string `json:"name"`
	// ModelYear is nil when unknown.
	ModelYear *int `json:"model_year"`
	// Make, Model, VIN, and Plate are empty when unknown.
	Make  string `json:"make"`
	Model string `json:"model"`
	VIN   string `json:"vin"`
	Plate string `json:"plate"`
	// DistanceUnit is "mi" or "km": the unit of its odometer readings.
	DistanceUnit string `json:"distance_unit"`
	// VolumeUnit is "us_gal" or "l": the unit of its fuel volumes.
	VolumeUnit string `json:"volume_unit"`
	// InServiceOn is when it first went into service, where time-based
	// schedules start. AcquiredOn and AcquiredOdometer are when, and at what
	// reading in DistanceUnit, the garage got it, and RetiredOn is when it
	// left. Each date is YYYY-MM-DD, or empty when unknown, and
	// AcquiredOdometer is nil when unknown.
	InServiceOn      string `json:"in_service_on"`
	AcquiredOn       string `json:"acquired_on"`
	AcquiredOdometer *int64 `json:"acquired_odometer"`
	RetiredOn        string `json:"retired_on"`
	// Details is a JSON object holding anything else worth keeping, such as
	// oil capacity or a paint code. A vehicle without details has {}.
	Details json.RawMessage `json:"details"`
	Notes   string          `json:"notes"`
	// ImportSource names the importer and source row of an imported vehicle,
	// and is empty for one entered in Shadetree.
	ImportSource string `json:"import_source,omitempty"`
	// CreatedAt and UpdatedAt are when the vehicle was created and last
	// changed.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Fill is one fuel log in its vehicle's units.
type Fill struct {
	// ID is the fuel log's database identity.
	ID int64
	// FilledAt is the instant of the fill. Its location carries no meaning;
	// convert it to the garage timezone with [time.Time.In] before showing it.
	FilledAt time.Time
	// Odometer is a non-negative reading in whole units of the vehicle's
	// DistanceUnit.
	Odometer int64
	// Volume is in units of 10^-[fuel.VolumeScale] of the vehicle's
	// VolumeUnit, the scale fuel.Compute expects, and is positive. The
	// fuel_logs.volume column keeps the same four decimal places.
	Volume int64
	// UnitPrice is the non-negative price per VolumeUnit in units of 10^-4 of
	// the currency, the four decimal places of fuel_logs.unit_price, so
	// $3.4590 is 34590, or nil when unknown.
	UnitPrice *int64
	// CostCents is the fill's non-negative total cost in cents, or nil when
	// unknown.
	CostCents *int64
	// Partial is true when the tank was not filled to full.
	Partial bool
	// FollowsMissedFill is true when at least one fill between the previous
	// recorded fill and this one went unrecorded.
	FollowsMissedFill bool
	// FuelGrade, Station, and Notes are free text, empty when unrecorded.
	FuelGrade string
	Station   string
	Notes     string
	// ImportSource is the fill's import_source, which names the source tool
	// and record, as in "roadtrip:fuel:..." or "lubelogger:gasrecords:...".
	// It is empty for a fill that was not imported.
	ImportSource string
}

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
func (s *Store) Vehicles(ctx context.Context) ([]Vehicle, error) {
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
func (s *Store) Vehicle(ctx context.Context, id int64) (Vehicle, error) {
	vehicle, err := readVehicle(ctx, s.db, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Vehicle{}, fmt.Errorf("read vehicle %d: %w", id, err)
	}
	return vehicle, err
}

// readVehicle returns vehicle id, or [ErrNotFound] when it does not exist or
// has been deleted. Its other errors are redacted and carry no context of
// their own.
func readVehicle(ctx context.Context, q querier, id int64) (Vehicle, error) {
	rows, err := q.Query(ctx, `SELECT `+vehicleColumns+` FROM vehicles WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return Vehicle{}, database.Redact(err)
	}
	vehicle, err := pgx.CollectExactlyOneRow(rows, scanVehicle)
	if errors.Is(err, pgx.ErrNoRows) {
		return Vehicle{}, ErrNotFound
	}
	if err != nil {
		return Vehicle{}, database.Redact(err)
	}
	return vehicle, nil
}

// Fills returns a vehicle's fuel logs that have not been deleted, in the
// order that fuel.Compute needs: by odometer, then by time, then by ID. It
// returns an empty slice, not nil, when there are none. It does not check the
// vehicle itself, so an unknown or deleted vehicle's ID is not an error;
// callers that need that check call [Store.Vehicle] first.
func (s *Store) Fills(ctx context.Context, vehicleID int64) ([]Fill, error) {
	// Scaling volume and unit_price in SQL gives exact integers, so Go never
	// handles a numeric. The multipliers come from the Go scales rather than
	// literals so that the query cannot drift from fuel.VolumeScale; the
	// store tests check both against the columns' four decimal places.
	rows, err := s.db.Query(ctx, `SELECT id, filled_at, odometer, (volume * $2::bigint)::bigint,
			(unit_price * $3::bigint)::bigint, cost_cents, partial, follows_missed_fill,
			fuel_grade, station, notes, coalesce(import_source, '')
		FROM fuel_logs WHERE vehicle_id = $1 AND deleted_at IS NULL
		ORDER BY odometer, filled_at, id`, vehicleID, pow10(fuel.VolumeScale), pow10(unitPriceScale))
	if err != nil {
		return nil, fmt.Errorf("list vehicle %d fuel: %w", vehicleID, database.Redact(err))
	}
	fills, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Fill, error) {
		var f Fill
		err := row.Scan(&f.ID, &f.FilledAt, &f.Odometer, &f.Volume, &f.UnitPrice, &f.CostCents, &f.Partial,
			&f.FollowsMissedFill, &f.FuelGrade, &f.Station, &f.Notes, &f.ImportSource)
		return f, err
	})
	if err != nil {
		return nil, fmt.Errorf("list vehicle %d fuel: %w", vehicleID, database.Redact(err))
	}
	return fills, nil
}

// unitPriceScale is the number of decimal places that [Fill.UnitPrice]
// keeps, as in the fuel_logs.unit_price column.
const unitPriceScale = 4

// pow10 returns 10^n for a small non-negative n; the scales it converts are
// constants, so overflow cannot occur.
func pow10(n int) int64 {
	p := int64(1)
	for range n {
		p *= 10
	}
	return p
}

// vehicleColumns are the columns scanVehicle reads, in its order.
const vehicleColumns = `id, name, model_year, make, model, vin, plate, distance_unit, volume_unit,
	coalesce(to_char(in_service_on, 'YYYY-MM-DD'), ''), coalesce(to_char(acquired_on, 'YYYY-MM-DD'), ''),
	acquired_odometer, coalesce(to_char(retired_on, 'YYYY-MM-DD'), ''), details, notes, coalesce(import_source, ''),
	created_at, updated_at`

func scanVehicle(row pgx.CollectableRow) (Vehicle, error) {
	var v Vehicle
	err := row.Scan(&v.ID, &v.Name, &v.ModelYear, &v.Make, &v.Model, &v.VIN, &v.Plate, &v.DistanceUnit, &v.VolumeUnit,
		&v.InServiceOn, &v.AcquiredOn, &v.AcquiredOdometer, &v.RetiredOn, &v.Details, &v.Notes, &v.ImportSource,
		&v.CreatedAt, &v.UpdatedAt)
	return v, err
}
