package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/vehicle"
)

// ErrInvalidVehicle reports an invalid profile or a checkpoint that does
// not belong to this vehicle.
var ErrInvalidVehicle = errors.New("invalid vehicle profile")

// ErrStaleProfile means another edit changed the profile since it was read.
var ErrStaleProfile = errors.New("vehicle profile has changed")

// ErrVehicleNotFound covers both missing and withdrawn vehicles.
var ErrVehicleNotFound = errors.New("vehicle not found")

// CreateVehicle saves a validated profile on behalf of an authenticated
// administrator. Retries use [database.CreateRecord] and return the original
// ID even after subsequent edits. A new vehicle has no existing readings.
func CreateVehicle(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, v vehicle.Vehicle) (pgtype.UUID, error) {
	if v.Validate() != nil || v.OdometerInID != nil || v.OdometerOutID != nil {
		return pgtype.UUID{}, ErrInvalidVehicle
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/vehicles", v, func(tx pgx.Tx, id pgtype.UUID) error {
		_, err := tx.Exec(ctx, `INSERT INTO public.vehicles
			(id,display_name,vehicle_type,make,model,"trim",model_year,vin,manufacturer_serial,
			first_in_service_on,notes,acquired_on,odometer_in_id,retired_on,odometer_out_id,plate,odometer_unit)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, profileArgs(id, v)...)
		return profileError(err)
	})
}

// VehicleProfile returns the full writable profile and an opaque version for
// [ReplaceVehicle]. Only an administrator may read it. Retired vehicles
// remain accessible. Withdrawn vehicles return [ErrVehicleNotFound].
func VehicleProfile(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.Vehicle, string, error) {
	return profile(ctx, db, id, false)
}

type profileReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func profile(ctx context.Context, db profileReader, id pgtype.UUID, lock bool) (vehicle.Vehicle, string, error) {
	query := `SELECT display_name,vehicle_type,make,model,"trim",model_year,vin,manufacturer_serial,
		first_in_service_on,notes,acquired_on,odometer_in_id,retired_on,odometer_out_id,plate,odometer_unit
		FROM public.vehicles WHERE id=$1 AND deleted IS NULL`
	if lock {
		query += " FOR UPDATE"
	}
	var v vehicle.Vehicle
	err := db.QueryRow(ctx, query, id).Scan(
		&v.DisplayName, &v.VehicleType, &v.Make, &v.Model, &v.Trim, &v.ModelYear,
		&v.VIN, &v.ManufacturerSerial, &v.FirstInServiceOn, &v.Notes, &v.AcquiredOn,
		&v.OdometerInID, &v.RetiredOn, &v.OdometerOutID, &v.Plate, &v.OdometerUnit)
	if errors.Is(err, pgx.ErrNoRows) {
		return vehicle.Vehicle{}, "", ErrVehicleNotFound
	}
	if err != nil {
		return vehicle.Vehicle{}, "", fmt.Errorf("read vehicle: %w", database.Redact(err))
	}
	// Bind the version to the vehicle and the exact fields returned to the
	// editor. Two edits can share a transaction timestamp.
	data, err := json.Marshal(v)
	if err != nil {
		return vehicle.Vehicle{}, "", fmt.Errorf("encode profile: %w", err)
	}
	return v, fmt.Sprintf("%x", sha256.Sum256(append(id.Bytes[:], data...))), nil
}

// ReplaceVehicle replaces all writable fields for an authenticated
// administrator. Pass the version returned by [VehicleProfile]. A mismatch
// returns [ErrStaleProfile] without overwriting the current record.
func ReplaceVehicle(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, v vehicle.Vehicle) error {
	if v.Validate() != nil {
		return ErrInvalidVehicle
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, current, err := profile(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleProfile
		}
		return saveProfile(ctx, tx, id, v)
	})
}

func saveProfile(ctx context.Context, tx pgx.Tx, id pgtype.UUID, v vehicle.Vehicle) error {
	tag, err := tx.Exec(ctx, `UPDATE public.vehicles SET
		display_name=$2, vehicle_type=$3, make=$4, model=$5, "trim"=$6, model_year=$7,
		vin=$8, manufacturer_serial=$9, first_in_service_on=$10, notes=$11, acquired_on=$12,
		odometer_in_id=$13, retired_on=$14, odometer_out_id=$15, plate=$16, odometer_unit=$17
		WHERE id=$1 AND deleted IS NULL`, profileArgs(id, v)...)
	if err != nil {
		return profileError(err)
	}
	if tag.RowsAffected() != 1 {
		return ErrVehicleNotFound
	}
	return nil
}

func profileArgs(id pgtype.UUID, v vehicle.Vehicle) []any {
	return []any{id, v.DisplayName, v.VehicleType, v.Make, v.Model, v.Trim, v.ModelYear,
		v.VIN, v.ManufacturerSerial, v.FirstInServiceOn, v.Notes, v.AcquiredOn,
		v.OdometerInID, v.RetiredOn, v.OdometerOutID, v.Plate, v.OdometerUnit}
}

func profileError(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && (pe.Code == "22021" || pe.ConstraintName == "vehicles_odometer_in_fkey" ||
		pe.ConstraintName == "vehicles_odometer_out_fkey") {
		return fmt.Errorf("%w: %w", ErrInvalidVehicle, err)
	}
	return err
}
