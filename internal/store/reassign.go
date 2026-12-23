package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// ReassignReading moves an independent observation to another vehicle.
// Pass the version from [OdometerReading]. If a fill uses the observation,
// move both through [ReassignFill] or first unlink it with [ReplaceFill].
func ReassignReading(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, move vehicle.Reassignment) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := reading(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if err := lockDestination(ctx, tx, old.VehicleID, move.VehicleID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE public.odometer_readings SET vehicle_id=$1
			WHERE id=$2 AND vehicle_id=$3 AND deleted IS NULL`, move.VehicleID, id, old.VehicleID)
		return moveResult(tag, err)
	})
}

// ReassignFill moves a purchase and any linked observation in one transaction.
// Pass the version from [FuelFill]. Either version changing returns
// [ErrStaleRecord]. Other vehicle history can prevent the move. Attached
// originals keep their existing links to the records.
func ReassignFill(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, move fuel.Reassignment) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := fill(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if err := lockDestination(ctx, tx, old.VehicleID, move.VehicleID); err != nil {
			return err
		}
		if old.OdometerReadingID == nil {
			if move.OdometerReadingETag != nil {
				return validation.Error("omit odometer_reading_etag for a fill without a reading")
			}
			tag, err := tx.Exec(ctx, `UPDATE public.fuel_fills SET vehicle_id=$1
				WHERE id=$2 AND vehicle_id=$3 AND odometer_reading_id IS NULL AND deleted IS NULL`, move.VehicleID, id, old.VehicleID)
			return moveResult(tag, err)
		}
		if move.OdometerReadingETag == nil {
			return validation.Error("supply odometer_reading_etag to move the reading too, or unlink it first with PUT")
		}
		_, meterVersion, err := reading(ctx, tx, *old.OdometerReadingID, true)
		if err != nil {
			return err
		}
		if *move.OdometerReadingETag != `"`+meterVersion+`"` {
			return ErrStaleRecord
		}
		// PostgreSQL checks the vehicle/reading foreign key at statement
		// end. Move both rows in one statement so the link is never broken.
		tag, err := tx.Exec(ctx, `WITH moved AS (
			UPDATE public.odometer_readings SET vehicle_id=$1
			WHERE id=$4 AND vehicle_id=$3 AND deleted IS NULL RETURNING id
		)
		UPDATE public.fuel_fills f SET vehicle_id=$1 FROM moved
		WHERE f.id=$2 AND f.vehicle_id=$3 AND f.odometer_reading_id=moved.id AND f.deleted IS NULL`,
			move.VehicleID, id, old.VehicleID, *old.OdometerReadingID)
		return moveResult(tag, err)
	})
}

func lockDestination(ctx context.Context, tx pgx.Tx, from, to pgtype.UUID) error {
	if !to.Valid || from == to {
		return validation.Error("supply a different vehicle_id")
	}
	return lockVehicle(ctx, tx, to)
}

func moveResult(tag pgconn.CommandTag, err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23503" {
		if pe.ConstraintName == "fuel_fills_vehicle_reading_fkey" {
			return validation.Error("an active or withdrawn fill still links this reading to the original vehicle")
		}
		return validation.Error("another record on the original vehicle still uses this reading")
	}
	if err != nil {
		return database.Redact(err)
	}
	if tag.RowsAffected() != 1 {
		return ErrRecordNotFound
	}
	return nil
}

// Composite keys also cover withdrawn history. Never discard a link to
// force a move, even if the other record is no longer visible.
func moveLinkedRecord(ctx context.Context, tx pgx.Tx, id, from, to pgtype.UUID, query string) error {
	if err := lockDestination(ctx, tx, from, to); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, query, to, id)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23503" {
		return validation.Error("linked history still belongs to the original vehicle")
	}
	return recordError(err)
}
