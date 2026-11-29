package roadtrip_test

import (
	"errors"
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

// roadsterFills are a synthetic export for a vehicle also in LubeLogger.
// Road Trip's MPG is right at fills 2 and 4 and wrong at fill 7. Fill 5's
// reading is fractional, so fills 5 and 6 are not checked, and fill 8's
// calculation starts at a LubeLogger fill, so it is not checked either.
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

func TestImport(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	// The Road Trip import follows the LubeLogger import, which leaves the
	// vehicle and, here, one directly entered fill in Shadetree.
	exec(t, pool, `INSERT INTO vehicles (name, distance_unit, volume_unit, import_source)
			VALUES ('1999 Example Roadster', 'mi', 'us_gal', 'lubelogger:vehicles:1');
		INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, import_source)
			SELECT id, '2024-04-19T12:00:00Z', 2650, 5, 'lubelogger:gasrecords:50' FROM vehicles;
		INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, partial)
			SELECT id, '2024-05-01T12:00:00Z', 3000, 2, true FROM vehicles`)
	const othersQuery = `SELECT format('%s|%s|%s', vehicle_id, odometer, import_source) FROM fuel_logs
		WHERE import_source IS NULL OR NOT starts_with(import_source, 'roadtrip:') ORDER BY id`
	others := rows(t, pool, othersQuery)

	mapping := roadtrip.Mapping{"Test Roadster": 1, "Old Hatch": 0}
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
		return []roadtrip.Export{parse(t, "Test Roadster", roadster), parse(t, "Old Hatch", hatchFills)}
	}

	thirtyOne := 31.0
	wantReport := roadtrip.Report{Vehicles: []roadtrip.VehicleReport{
		{RoadTrip: "Old Hatch", Vehicle: "Old Hatch", Fills: 2, Volume: "18.0000", MPGChecked: 1},
		{RoadTrip: "Test Roadster", Vehicle: "1999 Example Roadster", Fills: 8, Volume: "59.0000", CostCents: 6510,
			MPGChecked: 3, MPGDifferent: []roadtrip.Difference{{Fill: 7, Odometer: 2500, RoadTrip: &thirtyOne, Shadetree: 29.9}}},
	}}
	wantFirst := "roadtrip:fuel:Test Roadster:1|lubelogger:vehicles:1|2024-03-01T14:00:00Z|1000|10.0000|3.5000|3500|f|t|91 Octane|Example Station|First"

	first, err := roadtrip.Import(ctx, pool, mapping, exports(t, roadsterFills))
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	assertReport(t, first, wantReport)
	stored := fillRows(t, pool)
	if len(stored) != 10 || stored[2] != wantFirst {
		t.Fatalf("stored fills =\n%s\nwant 10 with third\n%s", strings.Join(stored, "\n"), wantFirst)
	}
	ids := rows(t, pool, `SELECT format('%s=%s', import_source, id) FROM vehicles ORDER BY id`)

	t.Run("re-run gives the same result", func(t *testing.T) {
		// No trigger maintains updated_at, so the upsert has to set it.
		exec(t, pool, `UPDATE vehicles SET updated_at = '2000-01-01T00:00:00Z' WHERE import_source = 'roadtrip:vehicles:Old Hatch'`)
		again, err := roadtrip.Import(ctx, pool, mapping, exports(t, roadsterFills))
		if err != nil {
			t.Fatalf("second import: %v", err)
		}
		assertRows(t, rows(t, pool, `SELECT (updated_at > '2001-01-01T00:00:00Z')::text FROM vehicles
			WHERE import_source = 'roadtrip:vehicles:Old Hatch'`), []string{"true"})
		assertReport(t, again, wantReport)
		assertRows(t, fillRows(t, pool), stored)
		assertRows(t, rows(t, pool, `SELECT format('%s=%s', import_source, id) FROM vehicles ORDER BY id`), ids)
	})

	t.Run("re-run follows the export", func(t *testing.T) {
		changed, err := roadtrip.Import(ctx, pool, mapping, exports(t, roadsterFills[:7]))
		if err != nil {
			t.Fatalf("import of a shorter export: %v", err)
		}
		if got := changed.Vehicles[1]; got.Fills != 7 || got.Volume != "54.0000" {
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
	exec(t, pool, `INSERT INTO vehicles (name, distance_unit, volume_unit, import_source)
		VALUES ('Example', 'mi', 'us_gal', 'lubelogger:vehicles:1'), ('Metric', 'km', 'l', 'lubelogger:vehicles:2'),
			('Metric Hatch', 'km', 'l', 'roadtrip:vehicles:M')`)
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
			name:    "export without a mapping",
			mapping: roadtrip.Mapping{"A": 1},
			exports: []roadtrip.Export{parsed("A"), parsed("B")},
			wantErr: `no entry for Road Trip vehicle "B"`,
		},
		{
			name:    "mapping without an export",
			mapping: roadtrip.Mapping{"A": 1, "B": 0},
			exports: []roadtrip.Export{parsed("A")},
			wantErr: `lists "B", but no export`,
		},
		{
			name:    "two exports for one vehicle",
			mapping: roadtrip.Mapping{"A": 1},
			exports: []roadtrip.Export{parsed("A"), parsed("A")},
			wantErr: "two exports",
		},
		{
			name:    "two vehicles for one LubeLogger vehicle",
			mapping: roadtrip.Mapping{"A": 1, "B": 1},
			exports: []roadtrip.Export{parsed("A"), parsed("B")},
			wantErr: "to LubeLogger vehicle 1",
		},
		{
			name:    "LubeLogger vehicle not imported",
			mapping: roadtrip.Mapping{"A": 9},
			exports: []roadtrip.Export{parsed("A")},
			wantErr: "run `shadetree import lubelogger` first",
		},
		{
			name:    "metric vehicle",
			mapping: roadtrip.Mapping{"A": 2},
			exports: []roadtrip.Export{parsed("A")},
			wantErr: "not miles and US gallons",
		},
		{
			name:    "Road Trip-only vehicle no longer in miles and US gallons",
			mapping: roadtrip.Mapping{"M": 0},
			exports: []roadtrip.Export{parsed("M")},
			wantErr: `maps "M" to "M", which records km and l, not miles and US gallons`,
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
			// The refused upsert's rename is rolled back with the rest.
			assertRows(t, rows(t, pool, `SELECT name FROM vehicles WHERE import_source = 'roadtrip:vehicles:M'`),
				[]string{"Metric Hatch"})
		})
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
	_, err = roadtrip.Import(t.Context(), pool, roadtrip.Mapping{"A": 0}, []roadtrip.Export{parsed})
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
		{RoadTrip: "Old Hatch", Vehicle: "Old Hatch", Fills: 2, Volume: "18.0000", MPGChecked: 1},
		{RoadTrip: "Test Roadster", Vehicle: "1999 Example Roadster", Fills: 8, Volume: "59.0000", CostCents: 6510,
			MPGChecked: 3, MPGDifferent: []roadtrip.Difference{
				{Fill: 7, Odometer: 2500, RoadTrip: &roadTrip, Shadetree: 29.9},
				{Fill: 8, Odometer: 2800, Shadetree: 30},
			}},
	}}
	var out strings.Builder
	if err := report.Write(&out); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	want := `ROAD TRIP VEHICLE  SHADETREE VEHICLE      FILLS  GALLONS  COST   MPG CHECKED  MPG DIFFERENT
Old Hatch          Old Hatch              2      18.0000  0.00   1            0
Test Roadster      1999 Example Roadster  8      59.0000  65.10  3            2
Totals: vehicles 2, fills 10, MPG checked 4, MPG different 2.
MPG differs: Test Roadster fuel record 7 at 2500 mi: Road Trip 31, Shadetree 29.9000
MPG differs: Test Roadster fuel record 8 at 2800 mi: Road Trip none, Shadetree 30.0000
`
	if out.String() != want {
		t.Fatalf("Write() =\n%s\nwant\n%s", out.String(), want)
	}
}

func fillRows(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	return rows(t, pool, `SELECT concat_ws('|', f.import_source, v.import_source,
			to_char(f.filled_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), f.odometer, f.volume,
			coalesce(f.unit_price::text, ''), coalesce(f.cost_cents::text, ''), f.partial, f.follows_missed_fill,
			f.fuel_grade, f.station, f.notes)
		FROM fuel_logs f JOIN vehicles v ON v.id = f.vehicle_id
		WHERE starts_with(f.import_source, 'roadtrip:') ORDER BY f.import_source COLLATE "C"`)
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
	if len(got.Vehicles) != len(want.Vehicles) {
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
