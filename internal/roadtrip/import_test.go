package roadtrip_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/roadtrip"
)

// roadsterFills are a synthetic export for a vehicle that also has fuel from
// LubeLogger. Road Trip's MPG is right at fills 2 and 4 and wrong at fill 7.
// Fill 5's reading is fractional, so fills 5 and 6 are not checked, and fill
// 8's calculation starts at a LubeLogger fill, so it is not checked either.
var roadsterFills = []fill{
	{odometer: "1000", date: "2024-3-1 8:00", amount: "10", price: "3.5", total: "35.00", reset: "Reset",
		octane: "91 Octane", location: "Example Station", note: "First"},
	{odometer: "1300", date: "2024-3-8 8:00", amount: "10", total: "30.10", mpg: "30"},
	{odometer: "1500", date: "2024-3-15", amount: "4", partial: "Partial", mpg: "44.4444"},
	{odometer: "1700", date: "2024-3-22 8:00", amount: "5", mpg: "44.4444"},
	{odometer: "1900.5", date: "2024-3-29 8:00", amount: "5", mpg: "40.1"},
	{odometer: "2201", date: "2024-4-5 8:00", amount: "10", mpg: "30"},
	{odometer: "2500", date: "2024-4-12 8:00", amount: "10", mpg: "31"},
	{odometer: "2800", date: "2024-4-26 8:00", amount: "5", mpg: "60"},
}

var hatchFills = []fill{
	{odometer: "100", date: "2010-6-1 12:00", amount: "8", reset: "Reset"},
	{odometer: "400", date: "2010-6-8 12:00", amount: "10", mpg: "30"},
}

// vehiclesQuery reads every vehicle as it stands, to show that an import
// leaves them all as they were.
const vehiclesQuery = `SELECT format('%s|%s|%s|%s', id, name, updated_at, deleted_at) FROM vehicles ORDER BY id`

func TestImport(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	// The vehicles were entered in Shadetree. The roadster also has a fill
	// from LubeLogger and one entered by hand, which the import leaves alone.
	roadster := addVehicle(t, pool, "1999 Example Roadster", "mi", "us_gal")
	hatch := addVehicle(t, pool, "2010 Example Hatch", "mi", "us_gal")
	exec(t, pool, `INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, import_source)
			SELECT id, '2024-04-19T12:00:00Z', 2650, 5, 'lubelogger:gasrecords:50' FROM vehicles
			WHERE name = '1999 Example Roadster';
		INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, partial)
			SELECT id, '2024-05-01T12:00:00Z', 3000, 2, true FROM vehicles WHERE name = '1999 Example Roadster'`)
	const othersQuery = `SELECT format('%s|%s|%s', vehicle_id, odometer, import_source) FROM fuel_logs
		WHERE import_source IS NULL OR NOT starts_with(import_source, 'roadtrip:') ORDER BY id`
	others := rows(t, pool, othersQuery)
	vehicles := rows(t, pool, vehiclesQuery)

	mapping := roadtrip.Mapping{"Test Roadster": roadster, "Old Hatch": hatch, "Rental": 0}
	parse := func(t *testing.T, vehicle string, fills []fill) roadtrip.Export {
		t.Helper()
		chicago, err := time.LoadLocation("America/Chicago")
		if err != nil {
			t.Fatalf("load timezone: %v", err)
		}
		parsed, err := roadtrip.Parse(strings.NewReader(export(t, vehicle, "MPG", fills...)), chicago)
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		return parsed
	}
	exports := func(t *testing.T, roadster []fill) []roadtrip.Export {
		t.Helper()
		return []roadtrip.Export{parse(t, "Test Roadster", roadster), parse(t, "Old Hatch", hatchFills),
			parse(t, "Rental", hatchFills)}
	}

	thirtyOne := 31.0
	wantReport := roadtrip.Report{Vehicles: []roadtrip.VehicleReport{
		{RoadTrip: "Old Hatch", Vehicle: "2010 Example Hatch", Fills: 2, Volume: 180000, MPGChecked: 1},
		{RoadTrip: "Test Roadster", Vehicle: "1999 Example Roadster", Fills: 8, Volume: 590000, CostCents: 6510,
			MPGChecked: 3, MPGDifferent: []roadtrip.Difference{{Fill: 7, Odometer: 2500, RoadTrip: &thirtyOne, Shadetree: 29.9}}},
	}, Skipped: []string{"Rental"}}
	wantFirst := "roadtrip:fuel:Test Roadster:1|1999 Example Roadster|2024-03-01T14:00:00Z|1000|10.0000|3.5000|3500|f|t|91 Octane|Example Station|First"

	first, err := roadtrip.Import(ctx, pool, mapping, exports(t, roadsterFills))
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	assertReport(t, first, wantReport)
	stored := fillRows(t, pool)
	if len(stored) != 10 || stored[2] != wantFirst {
		t.Fatalf("stored fills =\n%s\nwant 10 with third\n%s", strings.Join(stored, "\n"), wantFirst)
	}
	assertRows(t, rows(t, pool, vehiclesQuery), vehicles)

	t.Run("re-run gives the same result", func(t *testing.T) {
		again, err := roadtrip.Import(ctx, pool, mapping, exports(t, roadsterFills))
		if err != nil {
			t.Fatalf("second import: %v", err)
		}
		assertReport(t, again, wantReport)
		assertRows(t, fillRows(t, pool), stored)
		assertRows(t, rows(t, pool, vehiclesQuery), vehicles)
	})

	t.Run("re-run follows the export", func(t *testing.T) {
		changed, err := roadtrip.Import(ctx, pool, mapping, exports(t, roadsterFills[:7]))
		if err != nil {
			t.Fatalf("import of a shorter export: %v", err)
		}
		if got := changed.Vehicles[1]; got.Fills != 7 || got.Volume != 540000 {
			t.Fatalf("report after removing a fill = %+v, want 7 fills and 54 gallons", got)
		}
		assertRows(t, fillRows(t, pool), slices.Delete(slices.Clone(stored), 9, 10))
	})

	t.Run("failed run changes nothing", func(t *testing.T) {
		before := fillRows(t, pool)
		// 100,000 gallons overflows numeric(9,4) when inserted.
		huge := append(slices.Clone(roadsterFills[:7]), fill{odometer: "3100", date: "2024-5-3", amount: "100000"})
		_, err := roadtrip.Import(ctx, pool, mapping, exports(t, huge))
		if err == nil || !strings.Contains(err.Error(), `"Test Roadster" fuel record 8`) {
			t.Fatalf("import with an oversized fill: error = %v, want failure naming record 8", err)
		}
		assertRows(t, fillRows(t, pool), before)
	})

	assertRows(t, rows(t, pool, othersQuery), others)
}

func TestImportRefusesIncompleteMapping(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	example := addVehicle(t, pool, "Example", "mi", "us_gal")
	metric := addVehicle(t, pool, "Metric", "km", "l")
	gone := addVehicle(t, pool, "Gone", "mi", "us_gal")
	exec(t, pool, fmt.Sprintf(`UPDATE vehicles SET deleted_at = now() WHERE id = %d`, gone))
	parsed := func(vehicle string) roadtrip.Export {
		parsed, err := roadtrip.Parse(strings.NewReader(export(t, vehicle, "MPG", hatchFills...)), time.UTC)
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		return parsed
	}
	tests := []struct {
		name    string
		mapping roadtrip.Mapping
		exports []roadtrip.Export
		wantErr string
	}{
		{
			name:    "empty mapping and no exports",
			mapping: roadtrip.Mapping{},
			wantErr: "lists no vehicles",
		},
		{
			name:    "nil mapping and no exports",
			wantErr: "lists no vehicles",
		},
		{
			name:    "exports without a mapping",
			mapping: roadtrip.Mapping{"A": example},
			exports: []roadtrip.Export{parsed("A"), parsed("C"), parsed("B")},
			wantErr: `Road Trip vehicles missing from the vehicle mapping: "B", "C"`,
		},
		{
			name:    "mapping without exports",
			mapping: roadtrip.Mapping{"A": example, "C": 0, "B": 0},
			exports: []roadtrip.Export{parsed("A")},
			wantErr: `vehicles in the vehicle mapping with no export: "B", "C"`,
		},
		{
			name:    "both at once",
			mapping: roadtrip.Mapping{"A": example, "B": 0},
			exports: []roadtrip.Export{parsed("A"), parsed("C")},
			wantErr: `mapping: "C"; vehicles in the vehicle mapping with no export: "B"`,
		},
		{
			name:    "two exports for one vehicle",
			mapping: roadtrip.Mapping{"A": example},
			exports: []roadtrip.Export{parsed("A"), parsed("A")},
			wantErr: "two exports",
		},
		{
			name:    "two Road Trip vehicles for one vehicle",
			mapping: roadtrip.Mapping{"A": example, "B": example},
			exports: []roadtrip.Export{parsed("A"), parsed("B")},
			wantErr: fmt.Sprintf(`maps both "A" and "B" to vehicle %d`, example),
		},
		{
			name:    "vehicle Shadetree doesn't have",
			mapping: roadtrip.Mapping{"A": gone + 100},
			exports: []roadtrip.Export{parsed("A")},
			wantErr: "which Shadetree doesn't have",
		},
		{
			name:    "deleted vehicle",
			mapping: roadtrip.Mapping{"A": gone},
			exports: []roadtrip.Export{parsed("A")},
			wantErr: fmt.Sprintf(`maps "A" to vehicle %d, "Gone", which is deleted`, gone),
		},
		{
			name:    "metric vehicle",
			mapping: roadtrip.Mapping{"A": metric},
			exports: []roadtrip.Export{parsed("A")},
			wantErr: `"Metric", which records km and l, not miles and US gallons`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := roadtrip.Import(t.Context(), pool, test.mapping, test.exports)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("Import() error = %v, want %q", err, test.wantErr)
			}
			if got := rows(t, pool, `SELECT id::text FROM fuel_logs`); len(got) != 0 {
				t.Fatalf("refused import left fills %v", got)
			}
		})
	}
}

// TestImportWaitsForPendingVehicleChange checks that the import's checks of a
// vehicle hold until it commits: an edit still in flight is waited for and
// then seen, so fuel in gallons never lands on a vehicle that the edit has
// just made metric.
func TestImportWaitsForPendingVehicleChange(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	id := addVehicle(t, pool, "Example", "mi", "us_gal")
	parsed, err := roadtrip.Parse(strings.NewReader(export(t, "A", "MPG", hatchFills...)), time.UTC)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	// An edit, locked and written as the store's ReplaceVehicle does, that
	// hasn't committed yet.
	edit, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin the edit: %v", err)
	}
	t.Cleanup(func() {
		// The pool can't close while the edit holds a connection.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := edit.Rollback(cleanupCtx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("roll back the edit: %v", err)
		}
	})
	if _, err := edit.Exec(ctx, `SELECT id FROM vehicles WHERE id = $1 FOR UPDATE`, id); err != nil {
		t.Fatalf("lock the vehicle: %v", err)
	}
	if _, err := edit.Exec(ctx, `UPDATE vehicles SET distance_unit = 'km', volume_unit = 'l' WHERE id = $1`, id); err != nil {
		t.Fatalf("edit the vehicle: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := roadtrip.Import(ctx, pool, roadtrip.Mapping{"A": id}, []roadtrip.Export{parsed})
		done <- err
	}()
	// Wait until the import is blocked behind the edit. One that checked the
	// vehicle without locking it blocks too, at its first fill's foreign key,
	// but having passed the units as they were before the edit.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-done:
			t.Fatalf("Import() returned %v without waiting for the edit", err)
		default:
		}
		var waiting int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatalf("look for the import's lock wait: %v", err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the import neither waited for the edit nor finished")
		}
	}
	if err := edit.Commit(ctx); err != nil {
		t.Fatalf("commit the edit: %v", err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "which records km and l, not miles and US gallons") {
		t.Fatalf("Import() error = %v, want the edited vehicle refused", err)
	}
	if got := rows(t, pool, `SELECT id::text FROM fuel_logs`); len(got) != 0 {
		t.Fatalf("refused import left fills %v", got)
	}
}

// TestImportRedactsConnectionFailure checks that a pool that cannot connect
// yields an error without the connection's user or database.
func TestImportRedactsConnectionFailure(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), "postgres://exampleuser@127.0.0.1:1/exampledb?connect_timeout=2")
	if err != nil {
		t.Fatalf("pgxpool.New() error = %v", err)
	}
	t.Cleanup(pool.Close)
	parsed, err := roadtrip.Parse(strings.NewReader(export(t, "A", "MPG", hatchFills...)), time.UTC)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	_, err = roadtrip.Import(t.Context(), pool, roadtrip.Mapping{"A": 1}, []roadtrip.Export{parsed})
	var connectErr *pgconn.ConnectError
	if !errors.As(err, &connectErr) {
		t.Fatalf("Import() error = %v, want one wrapping a *pgconn.ConnectError", err)
	}
	if text := err.Error(); !strings.Contains(text, "connect to database") ||
		strings.Contains(text, "exampleuser") || strings.Contains(text, "exampledb") || strings.Contains(text, "127.0.0.1") {
		t.Fatalf("Import() error = %q, want a redacted connection failure", text)
	}
}

func TestReportWrite(t *testing.T) {
	t.Parallel()
	roadTrip := 31.0
	report := roadtrip.Report{Vehicles: []roadtrip.VehicleReport{
		{RoadTrip: "Old Hatch", Vehicle: "Old Hatch", Fills: 2, Volume: 180000, MPGChecked: 1},
		{RoadTrip: "Test Roadster", Vehicle: "1999 Example Roadster", Fills: 8, Volume: 590000, CostCents: 6510,
			MPGChecked: 3, MPGDifferent: []roadtrip.Difference{
				{Fill: 7, Odometer: 2500, RoadTrip: &roadTrip, Shadetree: 29.9},
				{Fill: 8, Odometer: 2800, Shadetree: 30},
			}},
	}, Skipped: []string{"Rental", "Spare"}}
	var out strings.Builder
	if err := report.Write(&out); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	want := `ROAD TRIP VEHICLE  SHADETREE VEHICLE      FILLS  GALLONS  COST   MPG CHECKED  MPG DIFFERENT
Old Hatch          Old Hatch              2      18.0000  0.00   1            0
Test Roadster      1999 Example Roadster  8      59.0000  65.10  3            2
Totals: vehicles 2, fills 10, MPG checked 4, MPG different 2.
Skipped, as the vehicle mapping says: Rental, Spare.
MPG differs: Test Roadster fuel record 7 at 2500 mi: Road Trip 31, Shadetree 29.9000
MPG differs: Test Roadster fuel record 8 at 2800 mi: Road Trip none, Shadetree 30.0000
`
	if out.String() != want {
		t.Fatalf("Write() =\n%s\nwant\n%s", out.String(), want)
	}
}

func fillRows(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	return rows(t, pool, `SELECT concat_ws('|', f.import_source, v.name,
			to_char(f.filled_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), f.odometer, f.volume,
			coalesce(f.unit_price::text, ''), coalesce(f.cost_cents::text, ''), f.partial, f.follows_missed_fill,
			f.fuel_grade, f.station, f.notes)
		FROM fuel_logs f JOIN vehicles v ON v.id = f.vehicle_id
		WHERE starts_with(f.import_source, 'roadtrip:') ORDER BY f.import_source COLLATE "C"`)
}

// addVehicle enters a vehicle, as the API would, and returns its ID.
func addVehicle(t *testing.T, pool *pgxpool.Pool, name, distanceUnit, volumeUnit string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(t.Context(), `INSERT INTO vehicles (name, distance_unit, volume_unit) VALUES ($1, $2, $3)
		RETURNING id`, name, distanceUnit, volumeUnit).Scan(&id); err != nil {
		t.Fatalf("add vehicle %s: %v", name, err)
	}
	return id
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql); err != nil {
		t.Fatalf("exec: %v", err)
	}
}

func rows(t *testing.T, pool *pgxpool.Pool, query string) []string {
	t.Helper()
	result, err := pool.Query(t.Context(), query)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	got, err := pgx.CollectRows(result, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	return got
}

func assertRows(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("rows =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func assertReport(t *testing.T, got, want roadtrip.Report) {
	t.Helper()
	if len(got.Vehicles) != len(want.Vehicles) || !slices.Equal(got.Skipped, want.Skipped) {
		t.Fatalf("report = %+v, want %+v", got, want)
	}
	for i := range got.Vehicles {
		g, w := got.Vehicles[i], want.Vehicles[i]
		for j := range g.MPGDifferent {
			if j < len(w.MPGDifferent) && closeEnough(g.MPGDifferent[j].Shadetree, w.MPGDifferent[j].Shadetree) {
				g.MPGDifferent[j].Shadetree = w.MPGDifferent[j].Shadetree
			}
		}
		if !reflect.DeepEqual(g, w) {
			t.Fatalf("report vehicle %d = %+v, want %+v", i, g, w)
		}
	}
}

func closeEnough(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
