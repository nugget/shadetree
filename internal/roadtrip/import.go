package roadtrip

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/decimal"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/vehicle"
)

// fillSource prefixes the import_source of every fill this package writes,
// which is how a run finds the fuel it replaces.
const fillSource = "roadtrip:fuel:"

// mpgTolerance is the largest absolute difference, in miles per gallon, that
// still counts as agreement; it allows for Road Trip rounding its MPG to four
// places.
const mpgTolerance = 0.0005

// Report describes what an [Import] left in Shadetree, read back from the
// database inside the import's transaction, for reconciling against the
// exports. [Report.Write] prints it.
type Report struct {
	// Vehicles holds one entry per imported export, sorted by Road Trip
	// vehicle name in byte order.
	Vehicles []VehicleReport
	// Skipped names the exports whose vehicles the mapping skips, in the
	// same order, or is nil when it skips none.
	Skipped []string
}

// VehicleReport totals one export's imported fuel and its MPG check.
type VehicleReport struct {
	// RoadTrip is the vehicle's name in Road Trip.
	RoadTrip string
	// Vehicle is the current name of the Shadetree vehicle that received the
	// fuel.
	Vehicle string
	// Fills counts the vehicle's imported Road Trip fills.
	Fills int
	// Volume is the total imported fuel in US gallons.
	Volume fuel.Volume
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
// [github.com/nugget/shadetree/internal/database.Open] on a database whose
// vehicles were entered in Shadetree; a *[pgx.Conn] also works.
//
// Before starting the transaction, Import requires the mapping to list at
// least one vehicle, the exports and mapping to name the same Road Trip
// vehicles, once each, and no two vehicles to map to the same Shadetree
// vehicle, so a run always replaces the whole source and never just deletes
// it. When the exports and mapping disagree, the error names every vehicle
// they disagree on, so one run lists all the entries a mapping still needs.
// Inside the transaction, Import hard-deletes every fuel log whose
// import_source starts with roadtrip:fuel:, including soft-deleted ones,
// then, vehicle by vehicle in name order, inserts each fill with
// import_source roadtrip:fuel:<name>:<number> and reads back the totals and
// MPG check for the [Report]. Each mapped vehicle must exist in Shadetree,
// not be deleted, and record miles and US gallons. A skipped vehicle's
// export is read but none of its fuel is imported. Import never creates or
// changes a vehicle, so one dropped from the mapping keeps its record but
// loses its Road Trip fuel. Rows from other sources, and rows without an
// import_source, are never changed. An export with no fills leaves its
// vehicle with no Road Trip fuel.
//
// Against otherwise unchanged data, a run with the same inputs leaves the
// same fills and returns the same report, but fuel log IDs and timestamps
// change on every run because fills are reinserted. Import writes nothing
// unless it succeeds: any error, including ctx ending, rolls the transaction
// back and returns an empty [Report]. Errors carry context and name the
// vehicle and fuel record where one is at fault; database errors are
// wrapped with %w. A failure to open a database connection is reported as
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
			vehicleID := mapping[export.Vehicle]
			if vehicleID == 0 {
				report.Skipped = append(report.Skipped, export.Vehicle)
				continue
			}
			vehicleName, err := resolveVehicle(ctx, tx, export.Vehicle, vehicleID)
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
// Shadetree vehicle. An empty mapping with no exports would otherwise pass
// and the import would only delete all Road Trip fuel. Two Road Trip
// vehicles can't share one, because each vehicle's totals count all of its
// Road Trip fuel.
func checkCoverage(mapping Mapping, exports []Export) error {
	if len(mapping) == 0 {
		return errors.New("the vehicle mapping lists no vehicles")
	}
	seen := make(map[string]bool, len(exports))
	var unmapped []string
	for _, export := range exports {
		if seen[export.Vehicle] {
			return fmt.Errorf("two exports are for Road Trip vehicle %q", export.Vehicle)
		}
		seen[export.Vehicle] = true
		if _, ok := mapping[export.Vehicle]; !ok {
			unmapped = append(unmapped, export.Vehicle)
		}
	}
	names := slices.Sorted(maps.Keys(mapping))
	var problems []string
	if len(unmapped) > 0 {
		slices.Sort(unmapped)
		problems = append(problems, "Road Trip vehicles missing from the vehicle mapping: "+quoted(unmapped))
	}
	if missing := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return seen[name] }); len(missing) > 0 {
		problems = append(problems, "vehicles in the vehicle mapping with no export: "+quoted(missing))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	targets := make(map[int64]string, len(mapping))
	for _, name := range names {
		id := mapping[name]
		if other, ok := targets[id]; ok && id != 0 {
			return fmt.Errorf("the vehicle mapping maps both %q and %q to vehicle %d", other, name, id)
		}
		targets[id] = name
	}
	return nil
}

// quoted quotes each name and joins them with commas.
func quoted(names []string) string {
	list := make([]string, len(names))
	for i, name := range names {
		list[i] = strconv.Quote(name)
	}
	return strings.Join(list, ", ")
}

// resolveVehicle returns the name of the Shadetree vehicle that receives a
// Road Trip vehicle's fuel, and requires it to exist, not be deleted, and
// record miles and US gallons, the units Road Trip's fills are read in.
// Fuel for a deleted vehicle would vanish from every page, so a mapping that
// names one is taken for a mistake. The row is locked FOR SHARE so that the
// checks hold until the import commits: an edit or delete still in flight,
// which locks the row FOR UPDATE, is waited for and then seen, and one that
// starts later waits for the import.
func resolveVehicle(ctx context.Context, tx pgx.Tx, roadTripName string, id int64) (string, error) {
	var name string
	var deleted bool
	var distanceUnit vehicle.DistanceUnit
	var volumeUnit vehicle.VolumeUnit
	err := tx.QueryRow(ctx, `SELECT name, deleted_at IS NOT NULL, distance_unit, volume_unit FROM vehicles
		WHERE id = $1 FOR SHARE`, id).Scan(&name, &deleted, &distanceUnit, &volumeUnit)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", fmt.Errorf("the vehicle mapping maps %q to vehicle %d, which Shadetree doesn't have", roadTripName, id)
	case err != nil:
		return "", fmt.Errorf("find vehicle %d: %w", id, err)
	case deleted:
		return "", fmt.Errorf("the vehicle mapping maps %q to vehicle %d, %q, which is deleted", roadTripName, id, name)
	case distanceUnit != vehicle.Miles || volumeUnit != vehicle.USGallons:
		return "", fmt.Errorf("the vehicle mapping maps %q to vehicle %d, %q, which records %s and %s, not miles and US gallons",
			roadTripName, id, name, distanceUnit, volumeUnit)
	}
	return name, nil
}

func insertFills(ctx context.Context, tx pgx.Tx, vehicleID int64, export Export) error {
	for _, fill := range export.Fills {
		_, err := tx.Exec(ctx, `INSERT INTO fuel_logs
			(vehicle_id, filled_at, odometer, volume, unit_price, cost_cents, partial, follows_missed_fill,
			 fuel_grade, station, notes, import_source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			vehicleID, fill.FilledAt, fill.Odometer, fill.Volume, fill.UnitPrice,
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
// against Road Trip's. It uses the same filter and order as store.Fills, so
// the check sees the MPG that Shadetree shows.
func summarize(ctx context.Context, tx pgx.Tx, vehicleID int64, export Export) (VehicleReport, error) {
	report := VehicleReport{RoadTrip: export.Vehicle}
	err := tx.QueryRow(ctx, `SELECT count(*), coalesce(sum(volume), 0), coalesce(sum(cost_cents), 0)
		FROM fuel_logs WHERE vehicle_id = $1 AND starts_with(import_source, $2)`,
		vehicleID, fillSource).Scan(&report.Fills, &report.Volume, &report.CostCents)
	if err != nil {
		return VehicleReport{}, fmt.Errorf("total Road Trip vehicle %q fuel: %w", export.Vehicle, err)
	}
	rows, err := tx.Query(ctx, `SELECT coalesce(import_source, ''), odometer, volume, partial, follows_missed_fill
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
// line of totals across vehicles, a line naming the skipped vehicles when
// there are any, then one line per fill whose MPG differs. A zero Report
// prints only the header and zero totals. Write returns the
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
		if _, err := fmt.Fprintf(table, "%s\t%s\t%d\t%s\t%s\t%d\t%d\n", v.RoadTrip, v.Vehicle, v.Fills,
			decimal.FormatScaled(int64(v.Volume), fuel.VolumeScale), decimal.FormatScaled(v.CostCents, 2), v.MPGChecked,
			len(v.MPGDifferent)); err != nil {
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
	if len(r.Skipped) > 0 {
		if _, err := fmt.Fprintf(w, "Skipped, as the vehicle mapping says: %s.\n", strings.Join(r.Skipped, ", ")); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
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
