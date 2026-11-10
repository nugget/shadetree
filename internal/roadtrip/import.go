package roadtrip

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/decimal"
	"github.com/nugget/shadetree/internal/fuel"
)

// Import sources, as prefixes of the import_source values this package
// writes or reads.
const (
	fillSource       = "roadtrip:fuel:"
	vehicleSource    = "roadtrip:vehicles:"
	lubeLoggerSource = "lubelogger:vehicles:"
)

// mpgTolerance allows for Road Trip rounding its MPG to four places.
const mpgTolerance = 0.0005

// Report describes what an import left in Shadetree, for reconciling against
// the exports.
type Report struct {
	// Vehicles are in Road Trip name order.
	Vehicles []VehicleReport
}

// VehicleReport totals one export's imported fuel and its MPG check.
type VehicleReport struct {
	// RoadTrip is the vehicle's name in Road Trip; Vehicle is its name in
	// Shadetree.
	RoadTrip string
	Vehicle  string
	Fills    int
	// Volume is the total imported fuel, in US gallons, to four places.
	Volume    string
	CostCents int64
	// MPGChecked counts full fills whose MPG Shadetree computes only from
	// this export's fills with whole-mile odometer readings; those are
	// compared with Road Trip's figure.
	MPGChecked int
	// MPGDifferent lists the checked fills whose MPG differs.
	MPGDifferent []Difference
}

// Difference is a checked fill whose MPG differs from Road Trip's.
type Difference struct {
	// Fill is the record's number in its export.
	Fill     int
	Odometer int64
	// RoadTrip and Shadetree are the two MPG figures; RoadTrip is nil when
	// Road Trip has none.
	RoadTrip  *float64
	Shadetree float64
}

// beginner starts transactions; *pgxpool.Pool satisfies it.
type beginner interface {
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// Import replaces all of Shadetree's Road Trip fuel with the exports' fills
// in one transaction. Every mapped vehicle needs exactly one export and every
// export a mapping, so a run always replaces the whole source. A vehicle
// mapped to LubeLogger must already have been imported from LubeLogger; one
// known only to Road Trip is created, or renamed, by its Road Trip name.
func Import(ctx context.Context, db beginner, mapping Mapping, exports []Export) (Report, error) {
	if err := checkCoverage(mapping, exports); err != nil {
		return Report{}, err
	}
	ordered := slices.Clone(exports)
	slices.SortFunc(ordered, func(a, b Export) int { return strings.Compare(a.Vehicle, b.Vehicle) })
	var report Report
	err := pgx.BeginTxFunc(ctx, db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM fuel_logs WHERE starts_with(import_source, $1)`, fillSource); err != nil {
			return fmt.Errorf("delete earlier Road Trip fuel: %w", err)
		}
		for _, export := range ordered {
			vehicleID, vehicleName, err := resolveVehicle(ctx, tx, export.Vehicle, mapping[export.Vehicle])
			if err != nil {
				return err
			}
			if err := insertFills(ctx, tx, vehicleID, export); err != nil {
				return err
			}
			vehicle, err := summarize(ctx, tx, vehicleID, export)
			if err != nil {
				return err
			}
			vehicle.Vehicle = vehicleName
			report.Vehicles = append(report.Vehicles, vehicle)
		}
		return nil
	})
	if err != nil {
		return Report{}, fmt.Errorf("import Road Trip: %w", err)
	}
	return report, nil
}

// checkCoverage requires the exports and the mapping to name the same
// vehicles, once each, and no two vehicles to share a LubeLogger vehicle.
func checkCoverage(mapping Mapping, exports []Export) error {
	seen := make(map[string]bool, len(exports))
	for _, export := range exports {
		if seen[export.Vehicle] {
			return fmt.Errorf("two exports are for Road Trip vehicle %q", export.Vehicle)
		}
		seen[export.Vehicle] = true
		if _, ok := mapping[export.Vehicle]; !ok {
			return fmt.Errorf("the vehicle mapping has no entry for Road Trip vehicle %q", export.Vehicle)
		}
	}
	targets := make(map[int64]string, len(mapping))
	for name, id := range mapping {
		if !seen[name] {
			return fmt.Errorf("the vehicle mapping lists %q, but no export for it was given", name)
		}
		if other, ok := targets[id]; ok && id != 0 {
			return fmt.Errorf("the vehicle mapping maps both %q and %q to LubeLogger vehicle %d", other, name, id)
		}
		targets[id] = name
	}
	return nil
}

// resolveVehicle returns the Shadetree vehicle that receives a Road Trip
// vehicle's fuel, and its name.
func resolveVehicle(ctx context.Context, tx pgx.Tx, roadTripName string, lubeLoggerID int64) (int64, string, error) {
	var id int64
	var name, distanceUnit, volumeUnit string
	if lubeLoggerID == 0 {
		err := tx.QueryRow(ctx, `INSERT INTO vehicles (name, distance_unit, volume_unit, import_source)
			VALUES ($1, 'mi', 'us_gal', $2)
			ON CONFLICT (import_source) DO UPDATE SET name = EXCLUDED.name
			RETURNING id, name`, roadTripName, vehicleSource+roadTripName).Scan(&id, &name)
		if err != nil {
			return 0, "", fmt.Errorf("write Road Trip vehicle %q: %w", roadTripName, err)
		}
		return id, name, nil
	}
	err := tx.QueryRow(ctx, `SELECT id, name, distance_unit, volume_unit FROM vehicles WHERE import_source = $1`,
		lubeLoggerSource+strconv.FormatInt(lubeLoggerID, 10)).Scan(&id, &name, &distanceUnit, &volumeUnit)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", fmt.Errorf("the vehicle mapping maps %q to LubeLogger vehicle %d, which Shadetree has not imported; run `shadetree import lubelogger` first",
			roadTripName, lubeLoggerID)
	}
	if err != nil {
		return 0, "", fmt.Errorf("find LubeLogger vehicle %d: %w", lubeLoggerID, err)
	}
	if distanceUnit != "mi" || volumeUnit != "us_gal" {
		return 0, "", fmt.Errorf("the vehicle mapping maps %q to %q, which records %s and %s, not miles and US gallons",
			roadTripName, name, distanceUnit, volumeUnit)
	}
	return id, name, nil
}

func insertFills(ctx context.Context, tx pgx.Tx, vehicleID int64, export Export) error {
	for _, fill := range export.Fills {
		var unitPrice *string
		if fill.UnitPrice != nil {
			price := decimal.FormatScaled(*fill.UnitPrice, 4)
			unitPrice = &price
		}
		_, err := tx.Exec(ctx, `INSERT INTO fuel_logs
			(vehicle_id, filled_at, odometer, volume, unit_price, cost_cents, partial, follows_missed_fill,
			 fuel_grade, station, notes, import_source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			vehicleID, fill.FilledAt, fill.Odometer, decimal.FormatScaled(fill.Volume, fuel.VolumeScale), unitPrice,
			fill.CostCents, fill.Partial, fill.FollowsMissedFill, fill.FuelGrade, fill.Station, fill.Notes,
			fillKey(export.Vehicle, fill.Number))
		if err != nil {
			return fmt.Errorf("write Road Trip vehicle %q fuel record %d: %w", export.Vehicle, fill.Number, err)
		}
	}
	return nil
}

func fillKey(vehicle string, number int) string {
	return fillSource + vehicle + ":" + strconv.Itoa(number)
}

// summarize totals the export's imported fuel and checks Shadetree's MPG,
// computed from all of the vehicle's fills, against Road Trip's.
func summarize(ctx context.Context, tx pgx.Tx, vehicleID int64, export Export) (VehicleReport, error) {
	report := VehicleReport{RoadTrip: export.Vehicle}
	err := tx.QueryRow(ctx, `SELECT count(*), coalesce(sum(volume), 0)::numeric(14, 4)::text, coalesce(sum(cost_cents), 0)
		FROM fuel_logs WHERE vehicle_id = $1 AND starts_with(import_source, $2)`,
		vehicleID, fillSource).Scan(&report.Fills, &report.Volume, &report.CostCents)
	if err != nil {
		return VehicleReport{}, fmt.Errorf("total Road Trip vehicle %q fuel: %w", export.Vehicle, err)
	}
	rows, err := tx.Query(ctx, `SELECT coalesce(import_source, ''), odometer, (volume * 10000)::bigint, partial, follows_missed_fill
		FROM fuel_logs WHERE vehicle_id = $1 AND deleted_at IS NULL
		ORDER BY odometer, filled_at, id`, vehicleID)
	if err != nil {
		return VehicleReport{}, fmt.Errorf("read vehicle %d fuel: %w", vehicleID, err)
	}
	var sources []string
	var fills []fuel.Fill
	var source string
	var fill fuel.Fill
	_, err = pgx.ForEachRow(rows, []any{&source, &fill.Odometer, &fill.Volume, &fill.Partial, &fill.FollowsMissedFill}, func() error {
		sources = append(sources, source)
		fills = append(fills, fill)
		return nil
	})
	if err != nil {
		return VehicleReport{}, fmt.Errorf("read vehicle %d fuel: %w", vehicleID, err)
	}
	checkMPG(&report, export, sources, fuel.Compute(fills))
	return report, nil
}

// checkMPG compares each full fill's computed MPG with Road Trip's where the
// calculation uses only this export's fills, all with whole-mile readings.
func checkMPG(report *VehicleReport, export Export, sources []string, economies []fuel.Economy) {
	byKey := make(map[string]Fill, len(export.Fills))
	for _, fill := range export.Fills {
		byKey[fillKey(export.Vehicle, fill.Number)] = fill
	}
	whole := func(source string) bool {
		fill, ok := byKey[source]
		return ok && !fill.Rounded
	}
	for i, economy := range economies {
		fill, ok := byKey[sources[i]]
		if !ok || fill.Partial || !economy.Valid {
			continue
		}
		if !slices.ContainsFunc(sources[economy.Since:i+1], func(s string) bool { return !whole(s) }) {
			report.MPGChecked++
			if fill.MPG == nil || math.Abs(*fill.MPG-economy.Value) > mpgTolerance {
				report.MPGDifferent = append(report.MPGDifferent, Difference{
					Fill: fill.Number, Odometer: fill.Odometer, RoadTrip: fill.MPG, Shadetree: economy.Value,
				})
			}
		}
	}
}

// Write prints the report as a table, one row per vehicle, then a summary
// line and any fills whose MPG differs.
func (r Report) Write(w io.Writer) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	var fills, checked, different int
	if _, err := fmt.Fprintln(table, "ROAD TRIP VEHICLE\tSHADETREE VEHICLE\tFILLS\tGALLONS\tCOST\tMPG CHECKED\tMPG DIFFERENT"); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	for _, v := range r.Vehicles {
		fills += v.Fills
		checked += v.MPGChecked
		different += len(v.MPGDifferent)
		if _, err := fmt.Fprintf(table, "%s\t%s\t%d\t%s\t%s\t%d\t%d\n", v.RoadTrip, v.Vehicle, v.Fills, v.Volume,
			decimal.FormatScaled(v.CostCents, 2), v.MPGChecked, len(v.MPGDifferent)); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
	}
	if err := table.Flush(); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	if _, err := fmt.Fprintf(w, "Totals: vehicles %d, fills %d, MPG checked %d, MPG different %d.\n",
		len(r.Vehicles), fills, checked, different); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	for _, v := range r.Vehicles {
		for _, d := range v.MPGDifferent {
			roadTrip := "none"
			if d.RoadTrip != nil {
				roadTrip = strconv.FormatFloat(*d.RoadTrip, 'f', -1, 64)
			}
			if _, err := fmt.Fprintf(w, "MPG differs: %s fuel record %d at %d mi: Road Trip %s, Shadetree %.4f\n",
				v.RoadTrip, d.Fill, d.Odometer, roadTrip, d.Shadetree); err != nil {
				return fmt.Errorf("write report: %w", err)
			}
		}
	}
	return nil
}
