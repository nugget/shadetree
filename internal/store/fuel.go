package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// CreateFill saves a purchase and its optional new observation in one
// attributed transaction. Repeating the same input and key returns the
// original fill ID. Read [FuelFill] to obtain the linked observation ID.
func CreateFill(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, p fuel.Purchase) (pgtype.UUID, error) {
	f := p.Fill
	if err := f.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	var reading vehicle.OdometerReading
	if m := p.Odometer; m != nil {
		reading = vehicle.OdometerReading{VehicleID: f.VehicleID, ObservedOn: f.FilledOn, ObservedAt: f.FilledAt,
			TimeZone: f.TimeZone, Reading: m.Reading, Unit: m.Unit}
		if f.OdometerReadingID != nil {
			return pgtype.UUID{}, validation.Error("supply either odometer or odometer_reading_id")
		}
		if err := reading.Validate(); err != nil {
			return pgtype.UUID{}, err
		}
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/fuel-fills", p, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockVehicle(ctx, tx, f.VehicleID); err != nil {
			return err
		}
		if p.Odometer != nil {
			meter, err := insertReading(ctx, tx, pgtype.UUID{}, reading)
			if err != nil {
				return err
			}
			f.OdometerReadingID = &meter
		} else if err := checkFillLink(ctx, tx, f); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, fillInsert, fillArgs(id, f)...)
		return recordError(err)
	})
}

// The composite key enforces vehicle identity, but a withdrawn reading
// still has a key. Prevent new links while preserving earlier evidence.
func checkFillLink(ctx context.Context, tx pgx.Tx, f fuel.Fill) error {
	if f.OdometerReadingID == nil {
		return nil
	}
	var found int
	err := tx.QueryRow(ctx, `SELECT 1 FROM public.odometer_readings
		WHERE vehicle_id=$1 AND id=$2 AND deleted IS NULL FOR SHARE`, f.VehicleID, f.OdometerReadingID).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return validation.Error("odometer_reading_id must identify a current reading on this vehicle")
	}
	return database.Redact(err)
}

// FillEntry identifies a fill in a vehicle's history. UnitPrice is the cost
// per original pump unit, rounded to four places. Unknown cost leaves it nil.
type FillEntry struct {
	ID pgtype.UUID `json:"id"`
	fuel.Fill
	UnitPrice *pgtype.Numeric `json:"unit_price,omitempty"`
}

// FillHistory lists up to [HistoryPageSize] purchases from a nonnegative
// offset, newest local day first. A nil next offset marks the last page.
func FillHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]FillEntry, *int, error) {
	// The price view already excludes withdrawn fills and vehicles.
	const query = "SELECT f.id," + fillColumns + `,p.unit_price
        FROM public.fuel_fill_prices p JOIN public.fuel_fills f ON p.fuel_fill_id=f.id
        WHERE f.vehicle_id=$1 ORDER BY f.filled_on DESC,f.filled_at DESC NULLS LAST,f.id DESC
        LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, vehicleID, offset, query, func(row pgx.CollectableRow) (FillEntry, error) {
		var entry FillEntry
		dest := append([]any{&entry.ID}, fillDest(&entry.Fill)...)
		err := row.Scan(append(dest, &entry.UnitPrice)...)
		return entry, err
	})
}

// FuelFill returns the writable purchase and version for [ReplaceFill].
// The returned record links to its reading by ID. Use [OdometerReading]
// to inspect or correct the observation independently.
func FuelFill(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (fuel.Fill, string, error) {
	return fill(ctx, db, id, false)
}

func fill(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (fuel.Fill, string, error) {
	query := "SELECT " + fillColumns + `
        FROM public.fuel_fills f JOIN public.vehicles v ON v.id=f.vehicle_id
        WHERE f.deleted IS NULL AND v.deleted IS NULL AND f.id=$1`
	if lock {
		query += " FOR NO KEY UPDATE OF f FOR SHARE OF v"
	}
	var f fuel.Fill
	err := db.QueryRow(ctx, query, numericText(), id).Scan(fillDest(&f)...)
	if err != nil {
		return fuel.Fill{}, "", recordError(err)
	}
	version, err := recordVersion(id, f)
	return f, version, err
}

// ReplaceFill replaces the purchase on the original vehicle at the version
// from [FuelFill]. Relinking or clearing the odometer leaves readings intact.
func ReplaceFill(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, f fuel.Fill) error {
	if err := f.Validate(); err != nil {
		return err
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := fill(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if version != current {
			return ErrStaleRecord
		}
		if old.VehicleID != f.VehicleID {
			return validation.Error("vehicle_id cannot change through PUT")
		}
		if f.OdometerReadingID != nil && (old.OdometerReadingID == nil || *old.OdometerReadingID != *f.OdometerReadingID) {
			if err := checkFillLink(ctx, tx, f); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, fillUpdate, fillArgs(id, f)...)
		return recordError(err)
	})
}
