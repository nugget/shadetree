package lubelogger

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"

	"github.com/jackc/pgx/v5"
)

// Import sources, as prefixes of the import_source values this package writes.
const (
	vehicleSource = "lubelogger:vehicles:"
	fillSource    = "lubelogger:gasrecords:"
)

// Report describes what an import left in Shadetree, for reconciling against
// LubeLogger.
type Report struct {
	// Vehicles lists every vehicle ever imported from LubeLogger, in the
	// order Shadetree first imported them.
	Vehicles []VehicleReport
}

// VehicleReport totals one vehicle's imported fuel.
type VehicleReport struct {
	Name  string
	Fills int
	// Volume is the total imported fuel, in US gallons, to four places.
	Volume    string
	CostCents int64
	// SyncedCopies is the number of fuel records skipped as copies made by
	// the Road Trip sync tool.
	SyncedCopies int
}

// Import replaces Shadetree's LubeLogger vehicles and fuel with snap in one
// transaction. Vehicles are upserted by LubeLogger ID and never deleted, so
// their Shadetree IDs survive re-runs. Every fill imported earlier is deleted
// and the snapshot's fills are inserted. Rows from other sources are untouched.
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
			copies[vehicleIDs[sourceID]] = count
		}
		report, err = summarize(ctx, tx, copies)
		return err
	})
	if err != nil {
		return Report{}, fmt.Errorf("import LubeLogger: %w", err)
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
				volume_unit = EXCLUDED.volume_unit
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

// Write prints the report as a table, one row per vehicle, followed by a
// summary line.
func (r Report) Write(w io.Writer) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fills, copies := 0, 0
	if _, err := fmt.Fprintln(table, "VEHICLE\tFILLS\tGALLONS\tCOST\tSYNCED COPIES SKIPPED"); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	for _, vehicle := range r.Vehicles {
		fills += vehicle.Fills
		copies += vehicle.SyncedCopies
		if _, err := fmt.Fprintf(table, "%s\t%d\t%s\t%d.%02d\t%d\n", vehicle.Name, vehicle.Fills, vehicle.Volume,
			vehicle.CostCents/100, vehicle.CostCents%100, vehicle.SyncedCopies); err != nil {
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
