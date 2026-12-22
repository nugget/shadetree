package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// CreateVehicle saves a validated profile on behalf of an authenticated
// user. Retries use [database.CreateRecord] and return the original
// ID even after subsequent edits. A new vehicle has no existing readings.
func CreateVehicle(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, v vehicle.Vehicle) (pgtype.UUID, error) {
	if err := v.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	if v.OdometerInID != nil || v.OdometerOutID != nil {
		return pgtype.UUID{}, validation.Error("create the vehicle before linking odometer checkpoints")
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/vehicles", v, func(tx pgx.Tx, id pgtype.UUID) error {
		_, err := tx.Exec(ctx, profileInsert, profileArgs(id, v)...)
		return recordError(err)
	})
}

// VehicleProfile returns the full writable profile and an opaque version for
// [ReplaceVehicle]. Retired vehicles remain accessible. Withdrawn vehicles return [ErrRecordNotFound].
func VehicleProfile(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.Vehicle, string, error) {
	return profile(ctx, db, id, false)
}

func profile(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (vehicle.Vehicle, string, error) {
	query := "SELECT " + profileColumns + " FROM public.vehicles v WHERE v.id=$1 AND v.deleted IS NULL"
	if lock {
		query += " FOR UPDATE"
	}
	var v vehicle.Vehicle
	err := db.QueryRow(ctx, query, id).Scan(profileDest(&v)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return vehicle.Vehicle{}, "", ErrRecordNotFound
	}
	if err != nil {
		return vehicle.Vehicle{}, "", fmt.Errorf("read vehicle: %w", database.Redact(err))
	}
	version, err := recordVersion(id, v)
	return v, version, err
}

// ReplaceVehicle replaces all writable fields for an authenticated
// user. Pass the version returned by [VehicleProfile]. A mismatch
// returns [ErrStaleRecord] without overwriting the current record.
func ReplaceVehicle(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, v vehicle.Vehicle) error {
	if err := v.Validate(); err != nil {
		return err
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := profile(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if err := checkReadingLink(ctx, tx, id, old.OdometerInID, v.OdometerInID); err != nil {
			return err
		}
		if err := checkReadingLink(ctx, tx, id, old.OdometerOutID, v.OdometerOutID); err != nil {
			return err
		}
		return saveProfile(ctx, tx, id, v)
	})
}

func saveProfile(ctx context.Context, tx pgx.Tx, id pgtype.UUID, v vehicle.Vehicle) error {
	tag, err := tx.Exec(ctx, profileUpdate, profileArgs(id, v)...)
	if err != nil {
		return recordError(err)
	}
	if tag.RowsAffected() != 1 {
		return ErrRecordNotFound
	}
	return nil
}
