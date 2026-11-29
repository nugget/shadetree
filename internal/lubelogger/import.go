package lubelogger

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/decimal"
)

// Import sources, as prefixes of the import_source values this package writes;
// the LubeLogger ID follows. They must not change: rows already imported carry
// them, internal/roadtrip repeats vehicleSource to find LubeLogger vehicles,
// and internal/web matches the shared "lubelogger:" prefix.
const (
	vehicleSource = "lubelogger:vehicles:"
	fillSource    = "lubelogger:gasrecords:"
)

// Report describes what an [Import] left in Shadetree, for reconciling against
// LubeLogger. It counts only fills imported from LubeLogger, not fills from Road
// Trip or with no import_source on the same vehicles.
type Report struct {
	// Vehicles lists every vehicle ever imported from LubeLogger, including
	// any no longer in the snapshot, in the order Shadetree first imported
	// them.
	Vehicles []VehicleReport
}

// VehicleReport totals one vehicle's fuel imported from LubeLogger.
type VehicleReport struct {
	// Name is the vehicle's name in Shadetree.
	Name string
	// Fills is the number of imported fills.
	Fills int
	// Volume is the total imported fuel in US gallons with exactly four
	// places, "0.0000" when there are no fills.
	Volume string
	// CostCents is the total imported cost in cents. Import never reports a
	// negative total; [Report.Write] would print one with a leading "-".
	CostCents int64
	// SyncedCopies is the number of fuel records this run skipped as copies
	// made by the Road Trip sync tool, zero for a vehicle not in the
	// snapshot.
	SyncedCopies int
}

// Import writes snap to Shadetree in one transaction on db, typically a pool from
// [github.com/nugget/shadetree/internal/database.Open] whose schema
// [github.com/nugget/shadetree/internal/database.Migrate] has brought up to
// date.
//
// Vehicles are upserted by import_source and never deleted, so their Shadetree
// IDs survive re-runs; each upsert overwrites the name, year, make, model, VIN,
// and plate, and sets the units to miles and US gallons. Every fill imported
// from LubeLogger earlier is then hard-deleted, on any vehicle, and the
// snapshot's fills are inserted. Against otherwise unchanged data, running
// Import again with the same snapshot gives the same rows, apart from fill IDs
// and the timestamps of the rows it rewrites.
// Vehicles imported earlier but missing from snap are kept unchanged. Rows
// with any other import_source, or none, are untouched, including Road Trip
// fills on LubeLogger vehicles.
//
// On any error Import rolls back and changes nothing. It fails when ctx ends,
// when the transaction cannot begin or commit, when a fill's vehicle or a
// vehicle ID in snap.SyncedCopies is not in snap.Vehicles, or when a value
// does not fit a Shadetree column type or constraint, such as a volume of
// 100,000 gallons or more or an odometer above 2,147,483,647. Errors are
// wrapped with "import LubeLogger" and name the LubeLogger record ID where
// one applies. A failure to connect is reported by its cause alone, as
// [github.com/nugget/shadetree/internal/database.Redact] does, so the error
// text never repeats the connection string's user, database, or hosts.
func Import(ctx context.Context, db beginner, snap Snapshot) (Report, error) {
	var report Report
	err := pgx.BeginTxFunc(ctx, db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		vehicleIDs, err := upsertVehicles(ctx, tx, snap.Vehicles)
		if err != nil {
			return err
		}
		if err := replaceFills(ctx, tx, vehicleIDs, snap.Fills); err != nil {
			return err
		}
		copies := make(map[int64]int, len(snap.SyncedCopies))
		for sourceID, count := range snap.SyncedCopies {
			vehicleID, ok := vehicleIDs[sourceID]
			if !ok {
				return fmt.Errorf("synced copies counted for LubeLogger vehicle %d, which is not in the snapshot", sourceID)
			}
			copies[vehicleID] = count
		}
		report, err = summarize(ctx, tx, copies)
		return err
	})
	if err != nil {
		// Only beginning the transaction can open a connection, so redacting
		// here covers every connection failure Import can see.
		return Report{}, fmt.Errorf("import LubeLogger: %w", database.Redact(err))
	}
	return report, nil
}

// upsertVehicles writes vehicles and returns their Shadetree IDs by LubeLogger
// ID.
func upsertVehicles(ctx context.Context, tx pgx.Tx, vehicles []Vehicle) (map[int64]int64, error) {
	ids := make(map[int64]int64, len(vehicles))
	for _, vehicle := range vehicles {
		var id int64
		err := tx.QueryRow(ctx, `INSERT INTO vehicles
			(name, model_year, make, model, vin, plate, distance_unit, volume_unit, import_source)
			VALUES ($1, $2, $3, $4, $5, $6, 'mi', 'us_gal', $7)
			ON CONFLICT (import_source) DO UPDATE SET
				name = EXCLUDED.name,
				model_year = EXCLUDED.model_year,
				make = EXCLUDED.make,
				model = EXCLUDED.model,
				vin = EXCLUDED.vin,
				plate = EXCLUDED.plate,
				distance_unit = EXCLUDED.distance_unit,
				volume_unit = EXCLUDED.volume_unit,
				updated_at = now()
			RETURNING id`,
			vehicle.Name, vehicle.ModelYear, vehicle.Make, vehicle.Model, vehicle.VIN, vehicle.Plate,
			vehicleSource+strconv.FormatInt(vehicle.SourceID, 10),
		).Scan(&id)
		if err != nil {
			return nil, fmt.Errorf("write LubeLogger vehicle %d: %w", vehicle.SourceID, err)
		}
		ids[vehicle.SourceID] = id
	}
	return ids, nil
}

// replaceFills deletes every fill imported from LubeLogger and inserts fills.
func replaceFills(ctx context.Context, tx pgx.Tx, vehicleIDs map[int64]int64, fills []Fill) error {
	if _, err := tx.Exec(ctx, `DELETE FROM fuel_logs WHERE starts_with(import_source, $1)`, fillSource); err != nil {
		return fmt.Errorf("delete earlier LubeLogger fuel: %w", err)
	}
	for _, fill := range fills {
		vehicleID, ok := vehicleIDs[fill.VehicleSourceID]
		if !ok {
			return fmt.Errorf("LubeLogger fuel record %d belongs to vehicle %d, which is not in the snapshot", fill.SourceID, fill.VehicleSourceID)
		}
		_, err := tx.Exec(ctx, `INSERT INTO fuel_logs
			(vehicle_id, filled_at, odometer, volume, cost_cents, partial, follows_missed_fill, station, notes, import_source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			vehicleID, fill.FilledAt, fill.Odometer, fill.Volume, fill.CostCents, fill.Partial,
			fill.FollowsMissedFill, fill.Station, fill.Notes, fillSource+strconv.FormatInt(fill.SourceID, 10))
		if err != nil {
			return fmt.Errorf("write LubeLogger fuel record %d: %w", fill.SourceID, err)
		}
	}
	return nil
}

// summarize totals the imported fuel of each vehicle imported from LubeLogger.
// copies gives the synced copies skipped, by Shadetree vehicle ID.
func summarize(ctx context.Context, tx pgx.Tx, copies map[int64]int) (Report, error) {
	rows, err := tx.Query(ctx, `SELECT v.id, v.name, count(f.id),
			coalesce(sum(f.volume), 0)::numeric(14, 4)::text, coalesce(sum(f.cost_cents), 0)
		FROM vehicles v
		LEFT JOIN fuel_logs f ON f.vehicle_id = v.id AND starts_with(f.import_source, $2)
		WHERE starts_with(v.import_source, $1)
		GROUP BY v.id
		ORDER BY v.id`, vehicleSource, fillSource)
	if err != nil {
		return Report{}, fmt.Errorf("total LubeLogger fuel: %w", err)
	}
	var report Report
	var id int64
	var vehicle VehicleReport
	_, err = pgx.ForEachRow(rows, []any{&id, &vehicle.Name, &vehicle.Fills, &vehicle.Volume, &vehicle.CostCents}, func() error {
		vehicle.SyncedCopies = copies[id]
		report.Vehicles = append(report.Vehicles, vehicle)
		return nil
	})
	if err != nil {
		return Report{}, fmt.Errorf("total LubeLogger fuel: %w", err)
	}
	return report, nil
}

// Write prints the report to w as a space-aligned table with a header row and
// one row per vehicle, in report order, showing volume in gallons and cost in
// dollars with two places, such as "35.43" or "-0.05", as
// [decimal.FormatScaled] writes them. A totals line follows the table. Errors
// from w are returned wrapped.
func (r Report) Write(w io.Writer) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fills, copies := 0, 0
	if _, err := fmt.Fprintln(table, "VEHICLE\tFILLS\tGALLONS\tCOST\tSYNCED COPIES SKIPPED"); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	for _, vehicle := range r.Vehicles {
		fills += vehicle.Fills
		copies += vehicle.SyncedCopies
		if _, err := fmt.Fprintf(table, "%s\t%d\t%s\t%s\t%d\n", vehicle.Name, vehicle.Fills, vehicle.Volume,
			decimal.FormatScaled(vehicle.CostCents, 2), vehicle.SyncedCopies); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
	}
	if err := table.Flush(); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	if _, err := fmt.Fprintf(w, "Totals: vehicles %d, fills %d, synced copies skipped %d.\n",
		len(r.Vehicles), fills, copies); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}
