// Package store reads Shadetree's vehicles and fuel logs for the web pages.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
)

// ErrNotFound reports a vehicle that does not exist or has been deleted.
var ErrNotFound = errors.New("not found")

// Vehicle is a vehicle and the units its fuel is recorded in.
type Vehicle struct {
	ID           int64
	Name         string
	ModelYear    *int
	Make         string
	Model        string
	DistanceUnit string
	VolumeUnit   string
}

// Fill is one fuel log in its vehicle's units.
type Fill struct {
	ID       int64
	FilledAt time.Time
	Odometer int64
	// Volume is in units of 10^-4 of the vehicle's volume unit.
	Volume int64
	// UnitPrice is in units of 10^-4 of the currency, or nil when unknown.
	UnitPrice *int64
	// CostCents is nil when unknown.
	CostCents         *int64
	Partial           bool
	FollowsMissedFill bool
	FuelGrade         string
	Station           string
	Notes             string
	// ImportSource is empty for a fill entered in Shadetree.
	ImportSource string
}

// Store reads from a Shadetree database. Its errors never carry the
// connection string's user, database, or host; see database.Redact.
type Store struct {
	db *pgxpool.Pool
}

// New returns a Store that reads through db.
func New(db *pgxpool.Pool) *Store { return &Store{db: db} }

// Vehicles returns every vehicle that has not been deleted, by name.
func (s *Store) Vehicles(ctx context.Context) ([]Vehicle, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name, model_year, make, model, distance_unit, volume_unit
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

// Vehicle returns the vehicle with the given ID, or ErrNotFound.
func (s *Store) Vehicle(ctx context.Context, id int64) (Vehicle, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name, model_year, make, model, distance_unit, volume_unit
		FROM vehicles WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return Vehicle{}, fmt.Errorf("read vehicle %d: %w", id, database.Redact(err))
	}
	vehicle, err := pgx.CollectExactlyOneRow(rows, scanVehicle)
	if errors.Is(err, pgx.ErrNoRows) {
		return Vehicle{}, ErrNotFound
	}
	if err != nil {
		return Vehicle{}, fmt.Errorf("read vehicle %d: %w", id, database.Redact(err))
	}
	return vehicle, nil
}

// Fills returns a vehicle's fuel logs that have not been deleted, in the
// order economy is computed: by odometer, then time, then ID.
func (s *Store) Fills(ctx context.Context, vehicleID int64) ([]Fill, error) {
	rows, err := s.db.Query(ctx, `SELECT id, filled_at, odometer, (volume * 10000)::bigint,
			(unit_price * 10000)::bigint, cost_cents, partial, follows_missed_fill,
			fuel_grade, station, notes, coalesce(import_source, '')
		FROM fuel_logs WHERE vehicle_id = $1 AND deleted_at IS NULL
		ORDER BY odometer, filled_at, id`, vehicleID)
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

func scanVehicle(row pgx.CollectableRow) (Vehicle, error) {
	var v Vehicle
	err := row.Scan(&v.ID, &v.Name, &v.ModelYear, &v.Make, &v.Model, &v.DistanceUnit, &v.VolumeUnit)
	return v, err
}
