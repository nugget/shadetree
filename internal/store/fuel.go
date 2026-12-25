package store

import (
	"context"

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
// A synthetic value cannot establish the reading at the pump.
func CreateFill(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, p fuel.Purchase) (pgtype.UUID, error) {
	f := p.Fill
	f.TimeZone = sourceZone(f.FilledAt, f.TimeZone)
	if err := f.ValidateFields(); err != nil {
		return pgtype.UUID{}, err
	}
	var reading vehicle.OdometerReading
	if m := p.Odometer; m != nil {
		reading = vehicle.OdometerReading{VehicleID: f.VehicleID, ObservedOn: f.FilledOn, ObservedAt: f.FilledAt,
			TimeZone: f.TimeZone, Reading: m.Reading, Unit: m.Unit, Origin: m.Origin}
		if m.Origin != nil && *m.Origin == "synthetic" {
			return pgtype.UUID{}, validation.Error("a fill cannot use a synthetic odometer reading")
		}
		if f.OdometerReadingID != nil {
			return pgtype.UUID{}, validation.Error("supply either odometer or odometer_reading_id")
		}
		if err := reading.ValidateFields(); err != nil {
			return pgtype.UUID{}, err
		}
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/fuel-fills", p, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := checkActualDays(ctx, tx, actualDay{"filled_on", &f.FilledOn}); err != nil {
			return err
		}
		// Existing receipts predate the clock checks. Validate the shared
		// instant only for a new write, keeping the original request intact.
		if err := validation.ObservationTime(f.FilledOn, f.FilledAt, f.TimeZone); err != nil {
			return err
		}
		if err := lockVehicle(ctx, tx, f.VehicleID); err != nil {
			return err
		}
		if p.Odometer != nil {
			meter, err := insertReading(ctx, tx, pgtype.UUID{}, reading)
			if err != nil {
				return err
			}
			f.OdometerReadingID = &meter
		} else if err := checkFillReading(ctx, tx, f); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, fillInsert, fillArgs(id, f)...)
		return recordError(err)
	})
}

// FillEntry identifies a fill in a vehicle's history. UnitPrice is the cost
// per original pump unit, rounded to four places. Unknown cost leaves it nil.
// OdometerReading is the linked observation, if any. Its day and unit belong
// to the reading and may differ from the purchase day and vehicle default.
type FillEntry struct {
	ID pgtype.UUID `json:"id"`
	fuel.Fill
	UnitPrice       *pgtype.Numeric          `json:"unit_price,omitempty"`
	OdometerReading *vehicle.OdometerReading `json:"odometer_reading,omitempty"`
}

// The price view already excludes withdrawn fills and vehicles.
const historyFills = "SELECT f.id," + fillColumns + `,p.unit_price,
    r.observed_on,r.reading,r.unit,r.observed_at,r.time_zone,r.origin
    FROM public.fuel_fill_prices p JOIN public.fuel_fills f ON p.fuel_fill_id=f.id
    LEFT JOIN public.odometer_readings r
      ON r.id=f.odometer_reading_id AND r.vehicle_id=f.vehicle_id AND r.deleted IS NULL`
const fillOrder = ` ORDER BY f.filled_on DESC,f.filled_at DESC NULLS LAST,f.id DESC LIMIT $2 OFFSET $3`

func scanFill(row pgx.CollectableRow) (FillEntry, error) {
	var entry FillEntry
	var reading vehicle.OdometerReading
	var unit *string
	dest := append([]any{&entry.ID}, fillDest(&entry.Fill)...)
	err := row.Scan(append(dest, &entry.UnitPrice, &reading.ObservedOn, &reading.Reading,
		&unit, &reading.ObservedAt, &reading.TimeZone, &reading.Origin)...)
	if unit != nil {
		reading.VehicleID, reading.Unit = entry.VehicleID, *unit
		entry.OdometerReading = &reading
	}
	return entry, err
}

// FillHistory lists up to [HistoryPageSize] purchases from a nonnegative
// offset, newest local day first. A nil next offset marks the last page.
func FillHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]FillEntry, *int, error) {
	return historyPage(ctx, db, vehicleID, offset, historyFills+" WHERE f.vehicle_id=$1"+fillOrder, scanFill)
}

// EventFills uses the same order and pagination as [FillHistory]. Return
// purchases between the event's inclusive actual dates for vehicles recorded
// as attending or linked without a plan or attendance record. A plan alone
// cannot confirm attendance.
// Missing either date yields an empty list. Overlapping events can show
// the same purchase. This lookup never assigns a fill to an event.
func EventFills(ctx context.Context, db *pgxpool.Pool, eventID pgtype.UUID, offset int) ([]FillEntry, *int, error) {
	const query = historyFills + ` JOIN (` + eventWindow + `) w
        ON w.vehicle_id=f.vehicle_id AND f.filled_on BETWEEN w.started_on AND w.finished_on` + fillOrder
	return historyPageFor(ctx, db, eventID, offset, query, "SELECT 1"+visibleEvents+" AND e.id=$1", scanFill)
}

// FuelFill returns the writable purchase and version for [ReplaceFill].
// The returned record links to its reading by ID. Use [OdometerReading]
// to inspect or correct the observation independently.
func FuelFill(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (fuel.Fill, string, error) {
	return fill(ctx, db, id, false)
}

func fill(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (fuel.Fill, string, error) {
	const visible = `
        FROM public.fuel_fills f JOIN public.vehicles v ON v.id=f.vehicle_id
        WHERE f.deleted IS NULL AND v.deleted IS NULL AND f.id=$1`
	query := "SELECT " + fillColumns + visible
	if lock {
		query += " FOR NO KEY UPDATE OF f FOR SHARE OF v"
	}
	var f fuel.Fill
	err := db.QueryRow(ctx, query, numericText(), id).Scan(fillDest(&f)...)
	if err != nil {
		return fuel.Fill{}, "", historyReadError(ctx, db, id, lock, visible, err)
	}
	version, err := recordVersion(id, f)
	return f, version, err
}

// ReplaceFill replaces the purchase on the original vehicle at the version
// from [FuelFill]. Relinking or clearing the odometer leaves readings intact.
// With an explicit reading and its quoted ETag, both replacements commit
// together. A stale version on either record returns [ErrStaleRecord].
func ReplaceFill(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, edit fuel.Replacement) error {
	f := edit.Fill
	if (edit.OdometerReading == nil) != (edit.OdometerReadingETag == nil) {
		return validation.Error("supply odometer_reading and odometer_reading_etag together")
	}
	f.TimeZone = sourceZone(f.FilledAt, f.TimeZone)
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
			return validation.Error("use PATCH to change vehicle_id")
		}
		if err := checkActualDays(ctx, tx, actualDay{"filled_on", &f.FilledOn}); err != nil {
			return err
		}
		if edit.OdometerReading != nil {
			if old.OdometerReadingID == nil || !sameID(old.OdometerReadingID, f.OdometerReadingID) {
				return validation.Error("keep the current odometer_reading_id when editing both records")
			}
			if err := replaceReading(ctx, tx, *old.OdometerReadingID, *edit.OdometerReadingETag, *edit.OdometerReading); err != nil {
				return err
			}
		} else if err := checkFillReading(ctx, tx, f); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, fillUpdate, fillArgs(id, f)...)
		return recordError(err)
	})
}

// Share the reading lock with other linkers and exclude concurrent corrections
// that could turn this observation into a synthetic value under the purchase.
func checkFillReading(ctx context.Context, tx pgx.Tx, f fuel.Fill) error {
	if f.OdometerReadingID == nil {
		return nil
	}
	return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.odometer_readings
        WHERE vehicle_id=$1 AND id=$2 AND deleted IS NULL AND origin IS DISTINCT FROM 'synthetic' FOR SHARE`, f.VehicleID, f.OdometerReadingID),
		"odometer_reading_id must identify a retained non-synthetic reading on this vehicle")
}
