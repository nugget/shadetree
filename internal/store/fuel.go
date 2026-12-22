package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/vehicle"
)

// CreateFill saves a purchase and its optional new observation in one
// attributed transaction. Repeating the same input and key returns the
// original fill ID. Read [FuelFill] to obtain the linked observation ID.
func CreateFill(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, p fuel.Purchase) (pgtype.UUID, error) {
	f := p.Fill
	if f.Validate() != nil {
		return pgtype.UUID{}, ErrInvalidRecord
	}
	var reading vehicle.OdometerReading
	if m := p.Odometer; m != nil {
		reading = vehicle.OdometerReading{VehicleID: f.VehicleID, ObservedOn: f.FilledOn, ObservedAt: f.FilledAt,
			TimeZone: f.TimeZone, Reading: m.Reading, Unit: m.Unit}
		if f.OdometerReadingID != nil || reading.Validate() != nil {
			return pgtype.UUID{}, ErrInvalidRecord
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
		return historyError(insertFill(ctx, tx, id, f))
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
		return ErrInvalidRecord
	}
	return database.Redact(err)
}

func fillArgs(id pgtype.UUID, f fuel.Fill) []any {
	return []any{id, f.VehicleID, f.OdometerReadingID, f.FilledOn, f.FilledAt, f.TimeZone, f.Volume, f.VolumeUnit,
		f.Cost, f.Currency, f.Partial, f.FuelEconomyReset, f.FuelGrade, f.Station, f.Brand, f.Latitude, f.Longitude,
		f.LocationAccuracyM, f.LocationSource, f.TemperatureC, f.ElevationM, f.PaymentSource,
		f.PaymentWallet, f.CardPresent, f.Notes}
}

func insertFill(ctx context.Context, tx pgx.Tx, id pgtype.UUID, f fuel.Fill) error {
	_, err := tx.Exec(ctx, `INSERT INTO public.fuel_fills
		(id,vehicle_id,odometer_reading_id,filled_on,filled_at,time_zone,volume,volume_unit,
		cost,currency,partial,fuel_economy_reset,fuel_grade,station,brand,latitude,longitude,
		location_accuracy_m,location_source,temperature_c,elevation_m,payment_source,
		payment_wallet,card_present,notes)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25)`,
		fillArgs(id, f)...)
	return err
}

// FillEntry identifies a fill in a vehicle's history. UnitPrice is the cost
// per original pump unit, rounded to four places. Unknown cost leaves it nil.
type FillEntry struct {
	ID pgtype.UUID `json:"id"`
	fuel.Fill
	UnitPrice *pgtype.Numeric `json:"unit_price,omitempty"`
}

const fillQuery = `SELECT f.id,f.vehicle_id,f.odometer_reading_id,f.filled_on,f.filled_at,f.time_zone,
	f.volume,f.volume_unit,f.cost,f.currency,f.partial,f.fuel_economy_reset,f.fuel_grade,f.station,
	f.brand,f.latitude,f.longitude,f.location_accuracy_m,f.location_source,f.temperature_c,f.elevation_m,
	f.payment_source,f.payment_wallet,f.card_present,f.notes,p.unit_price
	FROM public.fuel_fills f JOIN public.vehicles v ON v.id=f.vehicle_id
	JOIN public.fuel_fill_prices p ON p.fuel_fill_id=f.id
	WHERE f.deleted IS NULL AND v.deleted IS NULL`

func scanFill(row pgx.Row) (FillEntry, error) {
	var f FillEntry
	err := row.Scan(&f.ID, &f.VehicleID, &f.OdometerReadingID, &f.FilledOn, &f.FilledAt, &f.TimeZone, &f.Volume, &f.VolumeUnit,
		&f.Cost, &f.Currency, &f.Partial, &f.FuelEconomyReset, &f.FuelGrade, &f.Station, &f.Brand, &f.Latitude, &f.Longitude,
		&f.LocationAccuracyM, &f.LocationSource, &f.TemperatureC, &f.ElevationM, &f.PaymentSource, &f.PaymentWallet,
		&f.CardPresent, &f.Notes, &f.UnitPrice)
	return f, err
}

// FillHistory lists up to [HistoryPageSize] purchases from a nonnegative
// offset, newest local day first. A nil next offset marks the last page.
func FillHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]FillEntry, *int, error) {
	return historyPage(ctx, db, vehicleID, offset, fillQuery+`
		AND f.vehicle_id=$1 ORDER BY f.filled_on DESC,f.filled_at DESC NULLS LAST,f.id DESC
		LIMIT $2 OFFSET $3`, func(row pgx.CollectableRow) (FillEntry, error) { return scanFill(row) })
}

// FuelFill returns the writable purchase and version for [ReplaceFill].
// The returned record links to its reading by ID. Use [OdometerReading]
// to inspect or correct the observation independently.
func FuelFill(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (fuel.Fill, string, error) {
	return fill(ctx, db, id, false)
}

func fill(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (fuel.Fill, string, error) {
	query := fillQuery + " AND f.id=$1"
	if lock {
		query += " FOR NO KEY UPDATE OF f FOR SHARE OF v"
	}
	entry, err := scanFill(db.QueryRow(ctx, query, numericText(), id))
	if err != nil {
		return fuel.Fill{}, "", historyError(err)
	}
	version, err := recordVersion(id, entry.Fill)
	return entry.Fill, version, err
}

// ReplaceFill replaces the purchase on the original vehicle at the version
// from [FuelFill]. Relinking or clearing the odometer leaves readings intact.
func ReplaceFill(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, f fuel.Fill) error {
	if f.Validate() != nil {
		return ErrInvalidRecord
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
			return ErrInvalidRecord
		}
		if f.OdometerReadingID != nil && (old.OdometerReadingID == nil || *old.OdometerReadingID != *f.OdometerReadingID) {
			if err := checkFillLink(ctx, tx, f); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE public.fuel_fills SET odometer_reading_id=$3,filled_on=$4,filled_at=$5,
			time_zone=$6,volume=$7,volume_unit=$8,cost=$9,currency=$10,partial=$11,fuel_economy_reset=$12,
			fuel_grade=$13,station=$14,brand=$15,latitude=$16,longitude=$17,location_accuracy_m=$18,
			location_source=$19,temperature_c=$20,elevation_m=$21,payment_source=$22,payment_wallet=$23,
			card_present=$24,notes=$25 WHERE id=$1 AND vehicle_id=$2`, fillArgs(id, f)...)
		return historyError(err)
	})
}
