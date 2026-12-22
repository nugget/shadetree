package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/vehicle"
)

// CreateVehicle saves a validated profile on behalf of an authenticated
// user. Retries use [database.CreateRecord] and return the original
// ID even after subsequent edits. A new vehicle has no existing readings.
func CreateVehicle(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, v vehicle.Vehicle) (pgtype.UUID, error) {
	if v.Validate() != nil || v.OdometerInID != nil || v.OdometerOutID != nil {
		return pgtype.UUID{}, ErrInvalidRecord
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
// [ReplaceVehicle]. Retired vehicles remain accessible. Withdrawn vehicles return [ErrRecordNotFound].
func VehicleProfile(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.Vehicle, string, error) {
	return profile(ctx, db, id, false)
}

func profile(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (vehicle.Vehicle, string, error) {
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
	if v.Validate() != nil {
		return ErrInvalidRecord
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, current, err := profile(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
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
		return ErrRecordNotFound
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
		return fmt.Errorf("%w: %w", ErrInvalidRecord, err)
	}
	return err
}
