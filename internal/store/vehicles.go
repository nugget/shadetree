package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/vehicle"
)

// vinLockID is the transaction-level advisory lock key that makes VIN checks
// take turns, so two writes can't both find a VIN free and then both save
// it. Its bytes spell "vehicVIN".
const vinLockID int64 = 0x766568696356494e

// CreateVehicle normalizes and checks f, as [vehicle.Fields.Normalize]
// describes, and saves it as a new vehicle, with actor as the user who
// created it, and records a "vehicle_created" event. An actor of 0 records
// no user. It returns the vehicle as saved. Invalid input, including a VIN
// that another vehicle has, returns a *[check.Error] and changes nothing.
func (s *Store) CreateVehicle(ctx context.Context, actor int64, f vehicle.Fields) (vehicle.Vehicle, error) {
	if err := f.Normalize(); err != nil {
		return vehicle.Vehicle{}, err
	}
	var created vehicle.Vehicle
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := requireUniqueVIN(ctx, tx, f.VIN, 0); err != nil {
			return err
		}
		if err := requireStorableJSON(ctx, tx, "details", f.Details); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO vehicles (name, model_year, make, model, vin, plate, distance_unit,
				volume_unit, in_service_on, acquired_on, acquired_odometer, retired_on, details, notes, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::jsonb, $14,
				NULLIF($15::bigint, 0), NULLIF($15::bigint, 0))
			RETURNING id`, f.Name, f.ModelYear, f.Make, f.Model, f.VIN, f.Plate, f.DistanceUnit, f.VolumeUnit,
			f.InServiceOn, f.AcquiredOn, f.AcquiredOdometer, f.RetiredOn, string(f.Details), f.Notes,
			actor).Scan(&id); err != nil {
			return fmt.Errorf("create vehicle: %w", database.Redact(err))
		}
		after, err := readVehicle(ctx, tx, id)
		if err != nil {
			return fmt.Errorf("read vehicle %d: %w", id, err)
		}
		created = after
		return writeEvent(ctx, tx, actor, "vehicles", id, "vehicle_created", nil, &after)
	})
	if err != nil {
		return vehicle.Vehicle{}, err
	}
	return created, nil
}

// ReplaceVehicle normalizes and checks f, as [vehicle.Fields.Normalize]
// describes, and makes it the whole of vehicle id, with actor as the user who
// changed it, and records a "vehicle_updated" event holding the vehicle
// before and after. An actor of 0 records no user. It returns the vehicle as
// saved. It returns [ErrNotFound] for a vehicle that does not exist or has
// been deleted, [ErrReadOnly] for an imported one, and a *[check.Error] for
// invalid input; each changes nothing.
func (s *Store) ReplaceVehicle(ctx context.Context, actor, id int64, f vehicle.Fields) (vehicle.Vehicle, error) {
	if err := f.Normalize(); err != nil {
		return vehicle.Vehicle{}, err
	}
	var replaced vehicle.Vehicle
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockVehicle(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireUniqueVIN(ctx, tx, f.VIN, id); err != nil {
			return err
		}
		if err := requireStorableJSON(ctx, tx, "details", f.Details); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE vehicles SET name = $2, model_year = $3, make = $4, model = $5, vin = $6,
				plate = $7, distance_unit = $8, volume_unit = $9, in_service_on = $10, acquired_on = $11,
				acquired_odometer = $12, retired_on = $13, details = $14::jsonb, notes = $15,
				updated_by = NULLIF($16::bigint, 0), updated_at = now()
			WHERE id = $1`, id, f.Name, f.ModelYear, f.Make, f.Model, f.VIN, f.Plate, f.DistanceUnit,
			f.VolumeUnit, f.InServiceOn, f.AcquiredOn, f.AcquiredOdometer, f.RetiredOn, string(f.Details),
			f.Notes, actor); err != nil {
			return fmt.Errorf("update vehicle %d: %w", id, database.Redact(err))
		}
		after, err := readVehicle(ctx, tx, id)
		if err != nil {
			return fmt.Errorf("read vehicle %d: %w", id, err)
		}
		replaced = after
		return writeEvent(ctx, tx, actor, "vehicles", id, "vehicle_updated", &before, &after)
	})
	if err != nil {
		return vehicle.Vehicle{}, err
	}
	return replaced, nil
}

// DeleteVehicle marks vehicle id deleted, with actor as the user who deleted
// it, and records a "vehicle_deleted" event holding the vehicle as it was. An
// actor of 0 records no user. The row stays in the database, and so do the
// vehicle's fuel logs and work records. It returns [ErrNotFound] for a
// vehicle that does not exist or is already deleted, and [ErrReadOnly] for an
// imported one; each changes nothing.
func (s *Store) DeleteVehicle(ctx context.Context, actor, id int64) error {
	return s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockVehicle(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE vehicles SET deleted_at = now(), updated_at = now(),
				updated_by = NULLIF($2::bigint, 0) WHERE id = $1`, id, actor); err != nil {
			return fmt.Errorf("delete vehicle %d: %w", id, database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "vehicles", id, "vehicle_deleted", &before, nil)
	})
}

// lockVehicle locks vehicle id for the rest of tx and returns it as it is
// now. It returns [ErrNotFound] for a vehicle that does not exist or has been
// deleted, and [ErrReadOnly] for an imported one.
func lockVehicle(ctx context.Context, tx pgx.Tx, id int64) (vehicle.Vehicle, error) {
	var imported bool
	err := tx.QueryRow(ctx, `SELECT import_source IS NOT NULL FROM vehicles
		WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&imported)
	if errors.Is(err, pgx.ErrNoRows) {
		return vehicle.Vehicle{}, ErrNotFound
	}
	if err != nil {
		return vehicle.Vehicle{}, fmt.Errorf("lock vehicle %d: %w", id, database.Redact(err))
	}
	if imported {
		return vehicle.Vehicle{}, ErrReadOnly
	}
	v, err := readVehicle(ctx, tx, id)
	if err != nil {
		return vehicle.Vehicle{}, fmt.Errorf("read vehicle %d: %w", id, err)
	}
	return v, nil
}

// requireUniqueVIN returns a *check.Error when vin, which is upper case, is
// not empty and a vehicle other than except that has not been deleted has
// it in any case. Importers keep a VIN's case, so the stored one is
// upper-cased to compare. It first takes the VIN lock until tx ends: a
// concurrent write waits for this one to finish, and its own check then sees
// what this one saved.
func requireUniqueVIN(ctx context.Context, tx pgx.Tx, vin string, except int64) error {
	if vin == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, vinLockID); err != nil {
		return fmt.Errorf("lock VINs: %w", database.Redact(err))
	}
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vehicles
			WHERE upper(vin) = $1 AND id <> $2 AND deleted_at IS NULL)`, vin, except).Scan(&taken); err != nil {
		return fmt.Errorf("check VIN: %w", database.Redact(err))
	}
	if taken {
		return &check.Error{Field: "vin", Problem: "another vehicle has it"}
	}
	return nil
}
