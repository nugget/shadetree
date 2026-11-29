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

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/decimal"
	"github.com/nugget/shadetree/internal/fuel"
)

// Import sources, as prefixes of the import_source values this package
// writes or reads. lubeLoggerSource must match the vehicle prefix that
// internal/lubelogger writes, since that is how a [Mapping] ID finds its
// vehicle.
const (
	fillSource       = "roadtrip:fuel:"
	vehicleSource    = "roadtrip:vehicles:"
	lubeLoggerSource = "lubelogger:vehicles:"
)

// mpgTolerance is the largest absolute difference, in miles per gallon, that
// still counts as agreement; it allows for Road Trip rounding its MPG to four
// places.
const mpgTolerance = 0.0005

// Report describes what an [Import] left in Shadetree, read back from the
// database inside the import's transaction, for reconciling against the
// exports. [Report.Write] prints it.
type Report struct {
	// Vehicles holds one entry per export, sorted by Road Trip vehicle name
	// in byte order.
	Vehicles []VehicleReport
}

// VehicleReport totals one export's imported fuel and its MPG check.
type VehicleReport struct {
	// RoadTrip is the vehicle's name in Road Trip.
	RoadTrip string
	// Vehicle is the current name of the Shadetree vehicle that received the
	// fuel: the Road Trip name for a vehicle known only to Road Trip, or the
	// mapped LubeLogger vehicle's name in Shadetree.
	Vehicle string
	// Fills counts the vehicle's imported Road Trip fills.
	Fills int
	// Volume is the total imported fuel in US gallons, formatted by
	// PostgreSQL with exactly four decimal places, such as "59.0000".
	Volume string
	// CostCents is the total of the imported fills' costs in cents; a fill
	// without a total price adds nothing.
	CostCents int64
	// MPGChecked counts the export's full fills that have a computed MPG
	// and whose calculation, from its baseline full fill through the fill
	// itself, uses only this export's fills with whole-mile odometer
	// readings. Shadetree computes MPG from all of the vehicle's fuel logs
	// that are not soft-deleted, so a calculation that spans a fill from
	// LubeLogger or any other source is not checked.
	MPGChecked int
	// MPGDifferent lists the checked fills whose computed MPG differs from
	// Road Trip's by more than 0.0005, or for which Road Trip has none, in
	// odometer order, then fill time. It is nil when every checked fill
	// agrees.
	MPGDifferent []Difference
}

// Difference is a checked fill whose computed MPG differs from Road Trip's.
type Difference struct {
	// Fill is the record's [Fill.Number] in its export.
	Fill int
	// Odometer is the fill's reading in whole miles.
	Odometer int64
	// RoadTrip is Road Trip's MPG, or nil when Road Trip has none.
	RoadTrip *float64
	// Shadetree is the MPG Shadetree computes, in miles per US gallon.
	Shadetree float64
}

// beginner starts transactions. *pgxpool.Pool and *pgx.Conn satisfy it.
type beginner interface {
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// Import replaces all of Shadetree's Road Trip fuel with the exports' fills
// in one transaction on db, typically a pool from
// [github.com/nugget/shadetree/internal/database.Open] after migrations have
// run; a *[pgx.Conn] also works.
//
// Before starting the transaction, Import requires the mapping to list at
// least one vehicle, the exports and mapping to name the same Road Trip
// vehicles, once each, and no two vehicles to map to the same LubeLogger
// vehicle, so a run always replaces the whole source and never just deletes
// it. Inside the transaction, Import hard-deletes every fuel log whose
// import_source starts with roadtrip:fuel:, including soft-deleted ones,
// then, vehicle by vehicle in name order, inserts each fill with
// import_source roadtrip:fuel:<name>:<number> and reads back the totals and
// MPG check for the [Report]. A vehicle mapped to a LubeLogger ID must already
// have been imported from LubeLogger and record miles and US gallons. A
// vehicle mapped to 0 is created by its Road Trip name in miles and US
// gallons, or, on later runs, found by its import_source and given its Road
// Trip name again; it too must still record miles and US gallons. Vehicles are never deleted, so one
// dropped from the mapping keeps its record but loses its Road Trip fuel. Rows
// from other sources, and rows without an import_source, are never changed.
// An export with no fills leaves its vehicle with no Road Trip fuel.
//
// Against otherwise unchanged data, a run with the same inputs leaves the
// same fills and vehicle IDs and returns the same report, but fuel log IDs and
// the timestamps of the rows it rewrites change on every run because fills are
// reinserted and vehicles upserted. Import writes nothing
// unless it succeeds: any error,
// including ctx ending, rolls the transaction back and returns an empty
// [Report]. Errors carry context and name the vehicle and fuel record where
// one is at fault; database errors are wrapped with %w. A failure to open a
// database connection is reported as
// [github.com/nugget/shadetree/internal/database.Redact] reports it, by its
// cause alone and without the context of the step that hit it, so the error
// never repeats the connection's user, database, or host; [errors.Is] and
// [errors.As] still reach the underlying error. There are no sentinel errors.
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
		// Only beginning the transaction can open a connection, so redacting
		// here covers every connection failure Import can see.
		return Report{}, fmt.Errorf("import Road Trip: %w", database.Redact(err))
	}
	return report, nil
}

// checkCoverage requires a nonempty mapping, the exports and the mapping to
// name the same vehicles, once each, and no two vehicles to share a
// LubeLogger vehicle. An empty mapping with no exports would otherwise pass
// and the import would only delete all Road Trip fuel.
func checkCoverage(mapping Mapping, exports []Export) error {
	if len(mapping) == 0 {
		return errors.New("the vehicle mapping lists no vehicles")
	}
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
// vehicle's fuel, and its name, and requires it to record miles and US
// gallons. The upsert uses DO UPDATE rather than DO NOTHING so that RETURNING
// yields the existing row, with its current units, on a re-run; setting name
// also resets a Road Trip-only vehicle to its Road Trip name.
func resolveVehicle(ctx context.Context, tx pgx.Tx, roadTripName string, lubeLoggerID int64) (int64, string, error) {
	var id int64
	var name, distanceUnit, volumeUnit string
	if lubeLoggerID == 0 {
		err := tx.QueryRow(ctx, `INSERT INTO vehicles (name, distance_unit, volume_unit, import_source)
			VALUES ($1, 'mi', 'us_gal', $2)
			ON CONFLICT (import_source) DO UPDATE SET name = EXCLUDED.name, updated_at = now()
			RETURNING id, name, distance_unit, volume_unit`, roadTripName, vehicleSource+roadTripName).Scan(
			&id, &name, &distanceUnit, &volumeUnit)
		if err != nil {
			return 0, "", fmt.Errorf("write Road Trip vehicle %q: %w", roadTripName, err)
		}
	} else {
		err := tx.QueryRow(ctx, `SELECT id, name, distance_unit, volume_unit FROM vehicles WHERE import_source = $1`,
			lubeLoggerSource+strconv.FormatInt(lubeLoggerID, 10)).Scan(&id, &name, &distanceUnit, &volumeUnit)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", fmt.Errorf("the vehicle mapping maps %q to LubeLogger vehicle %d, which Shadetree has not imported; run `shadetree import lubelogger` first",
				roadTripName, lubeLoggerID)
		}
		if err != nil {
			return 0, "", fmt.Errorf("find LubeLogger vehicle %d: %w", lubeLoggerID, err)
		}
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

// fillKey is a fill's import_source. Every run replaces all Road Trip fuel,
// so a key only has to be unique within one run, and the record's position
// suffices.
func fillKey(vehicle string, number int) string {
	return fillSource + vehicle + ":" + strconv.Itoa(number)
}

// summarize totals the export's imported fuel and checks Shadetree's MPG,
// computed from all of the vehicle's fuel logs that are not soft-deleted,
// against Road Trip's. It reads volume back as text and scales it by
// 10^fuel.VolumeScale, as fuel.Compute expects, so the scale has one
// definition; it uses the same filter and order as store.Fills, so the check
// sees the MPG that Shadetree shows.
func summarize(ctx context.Context, tx pgx.Tx, vehicleID int64, export Export) (VehicleReport, error) {
	report := VehicleReport{RoadTrip: export.Vehicle}
	err := tx.QueryRow(ctx, `SELECT count(*), coalesce(sum(volume), 0)::numeric(14, 4)::text, coalesce(sum(cost_cents), 0)
		FROM fuel_logs WHERE vehicle_id = $1 AND starts_with(import_source, $2)`,
		vehicleID, fillSource).Scan(&report.Fills, &report.Volume, &report.CostCents)
	if err != nil {
		return VehicleReport{}, fmt.Errorf("total Road Trip vehicle %q fuel: %w", export.Vehicle, err)
	}
	rows, err := tx.Query(ctx, `SELECT coalesce(import_source, ''), odometer, volume::text, partial, follows_missed_fill
		FROM fuel_logs WHERE vehicle_id = $1 AND deleted_at IS NULL
		ORDER BY odometer, filled_at, id`, vehicleID)
	if err != nil {
		return VehicleReport{}, fmt.Errorf("read vehicle %d fuel: %w", vehicleID, err)
	}
	var sources []string
	var fills []fuel.Fill
	var source, volume string
	var fill fuel.Fill
	_, err = pgx.ForEachRow(rows, []any{&source, &fill.Odometer, &volume, &fill.Partial, &fill.FollowsMissedFill}, func() error {
		scaled, parseErr := decimal.ParseScaled(volume, fuel.VolumeScale)
		if parseErr != nil {
			return fmt.Errorf("volume: %w", parseErr)
		}
		fill.Volume = scaled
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
// sources and economies are parallel to the fills passed to fuel.Compute.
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

// Write prints the report to w as plain text: a space-aligned table with one
// row per vehicle, its cost in currency units with two decimal places, then a
// line of totals across vehicles, then one line per fill whose MPG differs.
// A zero Report prints only the header and zero totals. Write returns the
// first write error, wrapped; output before it has already been written.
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
