package lubelogger_test

import (
	"bytes"
	_ "embed"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/lubelogger"
)

//go:embed testdata/source.sql
var sourceSQL string

// TestImport imports the synthetic source, re-runs it unchanged, re-runs it
// after the source changes, and then fails a run part way, checking what
// Shadetree holds after each.
func TestImport(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sourceURL := dbtest.NewDatabase(t)
	sourceAdmin := dbtest.OpenPool(t, sourceURL)
	exec(t, sourceAdmin, sourceSQL)
	source, err := database.OpenReadOnly(ctx, dbtest.WithSetting(t, sourceURL, "pool_max_conns", "2"))
	if err != nil {
		t.Fatalf("open source read-only: %v", err)
	}
	t.Cleanup(source.Close)

	target := dbtest.NewPool(t)
	// Rows entered in Shadetree, or imported from another source, must
	// survive every LubeLogger import.
	exec(t, target, `INSERT INTO vehicles (name, distance_unit, volume_unit) VALUES ('Native car', 'mi', 'us_gal');
		INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume) SELECT id, now(), 10, 2 FROM vehicles;
		INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, import_source)
			SELECT id, now(), 20, 3, 'roadtrip:Native car:1' FROM vehicles`)
	const othersQuery = `SELECT format('%s|%s|%s|%s', id, vehicle_id, odometer, import_source) FROM fuel_logs
		WHERE import_source IS NULL OR NOT starts_with(import_source, 'lubelogger:') ORDER BY id`

	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatalf("load timezone: %v", err)
	}
	run := func(t *testing.T) (lubelogger.Report, error) {
		t.Helper()
		snap, err := lubelogger.Read(ctx, source, chicago)
		if err != nil {
			t.Fatalf("Read() error = %v", err)
		}
		return lubelogger.Import(ctx, target, snap)
	}

	wantVehicles := []string{
		"lubelogger:vehicles:1|1999 Example Roadster|1999|Example|Roadster|TESTVIN0000000001|TEST-001|mi|us_gal",
		"lubelogger:vehicles:2|LubeLogger vehicle 2||||||mi|us_gal",
		"lubelogger:vehicles:3|2020 Sample Hauler|2020|Sample|Hauler||TEST-003|mi|us_gal",
	}
	wantFills := []string{
		"lubelogger:gasrecords:10|lubelogger:vehicles:1|2024-03-05T06:00:00Z|1000|10.1250|3543|f|f|Example Station|Topped off",
		"lubelogger:gasrecords:13|lubelogger:vehicles:1|2024-03-20T05:00:00Z|1210|5.5000|0|t|t||5.00 gallons @ $3.00 from Example\nedited later",
		"lubelogger:gasrecords:14|lubelogger:vehicles:2|2024-11-03T05:00:00Z|52|1.0001|401|f|f||",
	}
	wantReport := lubelogger.Report{Vehicles: []lubelogger.VehicleReport{
		{Name: "1999 Example Roadster", Fills: 2, Volume: "15.6250", CostCents: 3543, SyncedCopies: 2},
		{Name: "LubeLogger vehicle 2", Fills: 1, Volume: "1.0001", CostCents: 401, SyncedCopies: 1},
		{Name: "2020 Sample Hauler", Fills: 0, Volume: "0.0000", CostCents: 0, SyncedCopies: 0},
	}}

	first, err := run(t)
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	assertReport(t, first, wantReport)
	assertRows(t, vehicleRows(t, target), wantVehicles)
	assertRows(t, fillRows(t, target), wantFills)
	ids := rows(t, target, `SELECT format('%s=%s', import_source, id) FROM vehicles WHERE import_source IS NOT NULL ORDER BY id`)

	// Fills entered in Shadetree or imported from Road Trip also land on
	// LubeLogger vehicles. Later runs must keep them and leave them out of
	// LubeLogger's totals.
	exec(t, target, `INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, cost_cents, import_source)
		SELECT id, now(), 2000, 7, 2100, s.source FROM vehicles, (VALUES (NULL), ('roadtrip:Roadster:1')) AS s (source)
		WHERE import_source = 'lubelogger:vehicles:1'`)
	others := rows(t, target, othersQuery)
	if len(others) != 4 {
		t.Fatalf("other sources' fills = %q, want 4", others)
	}

	t.Run("re-run gives the same result", func(t *testing.T) {
		again, err := run(t)
		if err != nil {
			t.Fatalf("second import: %v", err)
		}
		assertReport(t, again, wantReport)
		assertRows(t, vehicleRows(t, target), wantVehicles)
		assertRows(t, fillRows(t, target), wantFills)
		assertRows(t, rows(t, target, `SELECT format('%s=%s', import_source, id) FROM vehicles WHERE import_source IS NOT NULL ORDER BY id`), ids)
	})

	t.Run("re-run follows source changes", func(t *testing.T) {
		exec(t, sourceAdmin, `UPDATE app.vehicles SET data = data || '{"Year": 2000, "Make": "Exemplar",
				"Model": "Roadster S", "LicensePlate": "TEST-009",
				"ExtraFields": [{"Name": "VIN", "Value": "TESTVIN0000000009"}]}' WHERE id = 1;
			DELETE FROM app.gasrecords WHERE id = 13;
			DELETE FROM app.vehicles WHERE id = 3`)
		// No trigger maintains updated_at, so the upsert has to set it.
		exec(t, target, `UPDATE vehicles SET updated_at = '2000-01-01T00:00:00Z' WHERE import_source = 'lubelogger:vehicles:1'`)
		changed, err := run(t)
		if err != nil {
			t.Fatalf("import after source change: %v", err)
		}
		assertRows(t, rows(t, target, `SELECT (updated_at > '2001-01-01T00:00:00Z')::text FROM vehicles
			WHERE import_source = 'lubelogger:vehicles:1'`), []string{"true"})
		// A vehicle removed from LubeLogger stays, keeping its ID.
		assertReport(t, changed, lubelogger.Report{Vehicles: []lubelogger.VehicleReport{
			{Name: "2000 Exemplar Roadster S", Fills: 1, Volume: "10.1250", CostCents: 3543, SyncedCopies: 2},
			wantReport.Vehicles[1],
			wantReport.Vehicles[2],
		}})
		assertRows(t, vehicleRows(t, target), []string{
			"lubelogger:vehicles:1|2000 Exemplar Roadster S|2000|Exemplar|Roadster S|TESTVIN0000000009|TEST-009|mi|us_gal",
			wantVehicles[1],
			wantVehicles[2],
		})
		assertRows(t, rows(t, target, `SELECT format('%s=%s', import_source, id) FROM vehicles WHERE import_source IS NOT NULL ORDER BY id`), ids)
		assertRows(t, fillRows(t, target), []string{wantFills[0], wantFills[2]})
	})

	t.Run("failed run changes nothing", func(t *testing.T) {
		before := slices.Concat(vehicleRows(t, target), fillRows(t, target))
		// 100,000 gallons overflows numeric(9,4) when inserted.
		exec(t, sourceAdmin, `UPDATE app.vehicles SET data = jsonb_set(data, '{Make}', '"Renamed"') WHERE id = 2;
			INSERT INTO app.gasrecords VALUES (16, 2, '{"Date": "2024-12-01T00:00:00", "Mileage": 99,
				"Gallons": 100000, "Cost": 1, "IsFillToFull": true, "MissedFuelUp": false, "Notes": ""}')`)
		_, err := run(t)
		if err == nil || !strings.Contains(err.Error(), "fuel record 16") {
			t.Fatalf("import with an oversized fill: error = %v, want failure naming record 16", err)
		}
		assertRows(t, slices.Concat(vehicleRows(t, target), fillRows(t, target)), before)
	})

	assertRows(t, rows(t, target, othersQuery), others)
}

func TestReadRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		sql     string
		loc     *time.Location
		wantErr string
	}{
		{
			name:    "orphan fill",
			sql:     `INSERT INTO app.gasrecords VALUES (99, 42, '{"Notes": ""}')`,
			loc:     time.UTC,
			wantErr: "read LubeLogger: fuel records: LubeLogger fuel record 99 belongs to vehicle 42",
		},
		{name: "nil timezone", wantErr: "read LubeLogger: garage timezone is nil"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			source := dbtest.OpenPool(t, dbtest.NewDatabase(t))
			exec(t, source, sourceSQL)
			if test.sql != "" {
				exec(t, source, test.sql)
			}
			snap, err := lubelogger.Read(t.Context(), source, test.loc)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("Read() error = %v, want %q", err, test.wantErr)
			}
			if !reflect.DeepEqual(snap, lubelogger.Snapshot{}) {
				t.Fatalf("Read() returned a partial snapshot %+v", snap)
			}
		})
	}
}

// TestRedactsConnectionFailure checks that Read and Import report a failure
// to connect without the connection string's user, database, or host, and
// that the pgx error is still reachable.
func TestRedactsConnectionFailure(t *testing.T) {
	t.Parallel()
	// Nothing listens on port 1, and pgxpool connects only when Read or
	// Import begins its transaction.
	pool, err := pgxpool.New(t.Context(), "postgres://secretuser:secretpass@127.0.0.1:1/secretdb?connect_timeout=5")
	if err != nil {
		t.Fatalf("pgxpool.New() error = %v", err)
	}
	t.Cleanup(pool.Close)
	tests := []struct {
		name   string
		call   func() error
		prefix string
	}{
		{name: "Read", prefix: "read LubeLogger: connect to database: ", call: func() error {
			_, err := lubelogger.Read(t.Context(), pool, time.UTC)
			return err
		}},
		{name: "Import", prefix: "import LubeLogger: connect to database: ", call: func() error {
			_, err := lubelogger.Import(t.Context(), pool, lubelogger.Snapshot{})
			return err
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			err := test.call()
			if err == nil || !strings.HasPrefix(err.Error(), test.prefix) {
				t.Fatalf("error = %v, want prefix %q", err, test.prefix)
			}
			for _, secret := range []string{"secretuser", "secretpass", "secretdb", "127.0.0.1"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error %q repeats %q", err, secret)
				}
			}
			var connectErr *pgconn.ConnectError
			if !errors.As(err, &connectErr) {
				t.Fatalf("error %v does not wrap the pgx connect error", err)
			}
		})
	}
}

// TestImportRefusesInconsistentSnapshot checks that a hand-built snapshot
// naming a vehicle it does not contain fails, rolling back the vehicle
// upserts made before the check.
func TestImportRefusesInconsistentSnapshot(t *testing.T) {
	t.Parallel()
	fill := func(sourceID, vehicleSourceID int64) lubelogger.Fill {
		return lubelogger.Fill{SourceID: sourceID, VehicleSourceID: vehicleSourceID,
			FilledAt: time.Date(2024, 3, 5, 6, 0, 0, 0, time.UTC), Odometer: 1000, Volume: "10.1250", CostCents: 3543}
	}
	// Both bad snapshots rename vehicle 1 and add vehicle 2 before failing.
	vehicles := []lubelogger.Vehicle{{SourceID: 1, Name: "Renamed"}, {SourceID: 2, Name: "Added"}}
	tests := []struct {
		name    string
		snap    lubelogger.Snapshot
		wantErr string
	}{
		{
			name:    "fill of a missing vehicle",
			snap:    lubelogger.Snapshot{Vehicles: vehicles, Fills: []lubelogger.Fill{fill(10, 1), fill(11, 9)}, SyncedCopies: map[int64]int{1: 0, 2: 0}},
			wantErr: "import LubeLogger: LubeLogger fuel record 11 belongs to vehicle 9, which is not in the snapshot",
		},
		{
			name:    "synced copies of a missing vehicle",
			snap:    lubelogger.Snapshot{Vehicles: vehicles, Fills: []lubelogger.Fill{fill(10, 1)}, SyncedCopies: map[int64]int{1: 0, 2: 0, 9: 3}},
			wantErr: "import LubeLogger: synced copies counted for LubeLogger vehicle 9, which is not in the snapshot",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			target := dbtest.NewPool(t)
			good := lubelogger.Snapshot{
				Vehicles:     []lubelogger.Vehicle{{SourceID: 1, Name: "Original"}},
				Fills:        []lubelogger.Fill{fill(10, 1)},
				SyncedCopies: map[int64]int{1: 0},
			}
			if _, err := lubelogger.Import(t.Context(), target, good); err != nil {
				t.Fatalf("first import: %v", err)
			}
			before := slices.Concat(vehicleRows(t, target), fillRows(t, target))
			report, err := lubelogger.Import(t.Context(), target, test.snap)
			if err == nil || err.Error() != test.wantErr {
				t.Fatalf("Import() error = %v, want %q", err, test.wantErr)
			}
			assertReport(t, report, lubelogger.Report{})
			assertRows(t, slices.Concat(vehicleRows(t, target), fillRows(t, target)), before)
		})
	}
}

func TestReportWrite(t *testing.T) {
	t.Parallel()
	report := lubelogger.Report{Vehicles: []lubelogger.VehicleReport{
		{Name: "1999 Example Roadster", Fills: 2, Volume: "15.6250", CostCents: 3543, SyncedCopies: 2},
		{Name: "Hauler", Fills: 0, Volume: "0.0000", CostCents: 5, SyncedCopies: 10},
		// Import never reports a negative cost; Write still signs one.
		{Name: "Refund", Fills: 1, Volume: "1.0000", CostCents: -5, SyncedCopies: 0},
	}}
	var out bytes.Buffer
	if err := report.Write(&out); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	want := `VEHICLE                FILLS  GALLONS  COST   SYNCED COPIES SKIPPED
1999 Example Roadster  2      15.6250  35.43  2
Hauler                 0      0.0000   0.05   10
Refund                 1      1.0000   -0.05  0
Totals: vehicles 3, fills 3, synced copies skipped 12.
`
	if out.String() != want {
		t.Fatalf("Write() =\n%s\nwant\n%s", out.String(), want)
	}
}

func vehicleRows(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	return rows(t, pool, `SELECT concat_ws('|', import_source, name, coalesce(model_year::text, ''), make, model, vin, plate, distance_unit, volume_unit)
		FROM vehicles WHERE starts_with(import_source, 'lubelogger:') ORDER BY import_source`)
}

func fillRows(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	return rows(t, pool, `SELECT concat_ws('|', f.import_source, v.import_source,
			to_char(f.filled_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), f.odometer, f.volume,
			f.cost_cents, f.partial, f.follows_missed_fill, f.station, f.notes)
		FROM fuel_logs f JOIN vehicles v ON v.id = f.vehicle_id
		WHERE starts_with(f.import_source, 'lubelogger:') ORDER BY f.import_source`)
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

func assertReport(t *testing.T, got, want lubelogger.Report) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("report = %+v, want %+v", got, want)
	}
}
