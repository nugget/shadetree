package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// CreateReading records one independent observation for an authenticated user.
// The same key and input replay the original ID. Repeating a value with a new
// key records another observation, even on the same day.
func CreateReading(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, r vehicle.OdometerReading) (pgtype.UUID, error) {
	if err := r.ValidateFields(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/odometer-readings", r, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockVehicle(ctx, tx, r.VehicleID); err != nil {
			return err
		}
		return saveReading(ctx, tx, id, r)
	})
}

func saveReading(ctx context.Context, tx pgx.Tx, id pgtype.UUID, r vehicle.OdometerReading) error {
	if err := checkActualDays(ctx, tx, actualDay{"observed_on", &r.ObservedOn}); err != nil {
		return err
	}
	r.TimeZone = sourceZone(r.ObservedAt, r.TimeZone)
	if err := validation.ObservationTime(r.ObservedOn, r.ObservedAt, r.TimeZone); err != nil {
		return err
	}
	_, err := insertReading(ctx, tx, id, r)
	return err
}

// A standalone reading uses its retry receipt ID. A reading created inside
// a purchase needs its own ID since the receipt identifies the fill.
func insertReading(ctx context.Context, tx pgx.Tx, id pgtype.UUID, r vehicle.OdometerReading) (pgtype.UUID, error) {
	var result pgtype.UUID
	err := tx.QueryRow(ctx, readingInsert+" RETURNING id", readingArgs(id, r)...).Scan(&result)
	return result, recordError(err)
}

// ReadingEntry identifies a reading in a vehicle's history.
type ReadingEntry struct {
	ID pgtype.UUID `json:"id"`
	vehicle.OdometerReading
}

const visibleReadings = `
    FROM public.odometer_readings r JOIN public.vehicles v ON v.id=r.vehicle_id
	WHERE r.deleted IS NULL AND v.deleted IS NULL`

const readingQuery = "SELECT r.id," + readingColumns + visibleReadings

func scanReading(row pgx.Row) (ReadingEntry, error) {
	var r ReadingEntry
	err := row.Scan(append([]any{&r.ID}, readingDest(&r.OdometerReading)...)...)
	return r, err
}

const readingOrder = ` ORDER BY r.observed_on DESC,r.observed_at DESC NULLS LAST,r.id DESC LIMIT $2 OFFSET $3`

func scanHistoryReading(row pgx.CollectableRow) (ReadingEntry, error) { return scanReading(row) }

// ReadingHistory returns up to [HistoryPageSize] observations starting at a
// nonnegative offset. Newest local days come first, with timed readings before
// untimed ones. A nil next offset indicates the last page.
func ReadingHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]ReadingEntry, *int, error) {
	return historyPage(ctx, db, vehicleID, offset, readingQuery+" AND r.vehicle_id=$1"+readingOrder, scanHistoryReading)
}

// OdometerReading returns the editable observation and the version required by
// [ReplaceReading]. Retirement leaves the observation accessible.
func OdometerReading(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.OdometerReading, string, error) {
	return reading(ctx, db, id, false)
}

func reading(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (vehicle.OdometerReading, string, error) {
	const byID = " AND r.id=$1"
	query := readingQuery + byID
	var lockedVehicle pgtype.UUID
	if lock {
		// A checkpoint edit locks the vehicle before the reading. Lock
		// just the vehicle first here too, independently of join order.
		const parent = "SELECT v.id" + visibleReadings + byID + " FOR SHARE OF v"
		if err := db.QueryRow(ctx, parent, id).Scan(&lockedVehicle); err != nil {
			return vehicle.OdometerReading{}, "", historyReadError(ctx, db, id, lock, visibleReadings+byID, err)
		}
		query += " FOR NO KEY UPDATE OF r"
	}
	entry, err := scanReading(db.QueryRow(ctx, query, numericText(), id))
	if err != nil {
		return vehicle.OdometerReading{}, "", historyReadError(ctx, db, id, lock, visibleReadings+byID, err)
	}
	// A reassignment can commit between the two reads. Never edit a
	// reading under a lock on its former vehicle.
	if lock && entry.VehicleID != lockedVehicle {
		return vehicle.OdometerReading{}, "", ErrStaleRecord
	}
	version, err := recordVersion(id, entry.OdometerReading)
	return entry.OdometerReading, version, err
}

// ReplaceReading corrects an observation in place for all records that link
// to it. The vehicle must stay the same. Unlink any active fuel purchase
// before marking the reading synthetic. Pass the version from [OdometerReading].
func ReplaceReading(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, r vehicle.OdometerReading) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		return replaceReading(ctx, tx, id, `"`+version+`"`, r)
	})
}

// The same version check protects standalone and paired corrections.
func replaceReading(ctx context.Context, tx pgx.Tx, id pgtype.UUID, etag string, r vehicle.OdometerReading) error {
	r.TimeZone = sourceZone(r.ObservedAt, r.TimeZone)
	if err := r.Validate(); err != nil {
		return err
	}
	old, current, err := reading(ctx, tx, id, true)
	if err != nil {
		return err
	}
	if etag != `"`+current+`"` {
		return ErrStaleRecord
	}
	if old.VehicleID != r.VehicleID {
		return validation.Error("use PATCH to change vehicle_id")
	}
	if err := checkActualDays(ctx, tx, actualDay{"observed_on", &r.ObservedOn}); err != nil {
		return err
	}
	if r.Origin != nil && *r.Origin == "synthetic" {
		// The reading lock also serializes a new fill link. Check in a
		// fresh snapshot after waiting for any pending purchase.
		if err := requireLink(tx.QueryRow(ctx, `SELECT 1 WHERE NOT EXISTS
            (SELECT FROM public.fuel_fills WHERE odometer_reading_id=$1 AND deleted IS NULL)`, id),
			"unlink the fill before marking its reading synthetic"); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, readingUpdate, readingArgs(id, r)...)
	return recordError(err)
}

// The composite key enforces vehicle identity, but a withdrawn reading
// still has a key. Prevent new links while preserving earlier evidence.
func checkReadingLink(ctx context.Context, tx pgx.Tx, vehicleID pgtype.UUID, old, next *pgtype.UUID, field validation.Error) error {
	if next == nil || sameID(old, next) {
		return nil
	}
	return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.odometer_readings
		WHERE vehicle_id=$1 AND id=$2 AND deleted IS NULL FOR SHARE`, vehicleID, next),
		field+" must identify a retained reading on this vehicle")
}
