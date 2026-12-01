package database_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestLoadMigrations(t *testing.T) {
	t.Parallel()
	file := func(body string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(body)} }
	tests := []struct {
		name    string
		files   fstest.MapFS
		want    []int
		wantErr string
	}{
		{
			name:  "ordered by version",
			files: fstest.MapFS{"migrations/0002_b.sql": file("B"), "migrations/0001_a.sql": file("A")},
			want:  []int{1, 2},
		},
		{name: "empty", files: fstest.MapFS{"migrations": &fstest.MapFile{Mode: 0o755 | 1<<31}}, wantErr: "none found"},
		{name: "missing directory", files: fstest.MapFS{}, wantErr: "read migrations"},
		{name: "gap", files: fstest.MapFS{"migrations/0001_a.sql": file(""), "migrations/0003_c.sql": file("")}, wantErr: "out of sequence"},
		{name: "duplicate", files: fstest.MapFS{"migrations/0001_a.sql": file(""), "migrations/0001_b.sql": file("")}, wantErr: "out of sequence"},
		{name: "starts above one", files: fstest.MapFS{"migrations/0002_a.sql": file("")}, wantErr: "out of sequence"},
		{name: "bad name", files: fstest.MapFS{"migrations/1_a.sql": file("")}, wantErr: "NNNN_name.sql"},
		{name: "uppercase name", files: fstest.MapFS{"migrations/0001_Init.sql": file("")}, wantErr: "NNNN_name.sql"},
		{name: "subdirectory", files: fstest.MapFS{"migrations/0001_a.sql/x": file("")}, wantErr: "NNNN_name.sql"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := database.LoadMigrations(test.files)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("loadMigrations() error = %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadMigrations() error = %v", err)
			}
			versions := make([]int, len(got))
			for i, m := range got {
				versions[i] = m.Version()
			}
			if !slices.Equal(versions, test.want) {
				t.Fatalf("versions = %v, want %v", versions, test.want)
			}
		})
	}
}

func TestEmbeddedMigrationsLoad(t *testing.T) {
	t.Parallel()
	if _, err := database.LoadMigrations(database.EmbeddedMigrations); err != nil {
		t.Fatalf("embedded migrations: %v", err)
	}
}

func TestMigrateAppliesInOrderOnce(t *testing.T) {
	t.Parallel()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	migrations := []database.Migration{
		database.NewMigration(1, "0001_a.sql", "CREATE TABLE a (id integer); INSERT INTO a VALUES (1);"),
		database.NewMigration(2, "0002_b.sql", "INSERT INTO a VALUES (2);"),
	}
	for range 2 {
		if err := database.RunMigrations(t.Context(), pool, migrations, discardLogger()); err != nil {
			t.Fatalf("migrate() error = %v", err)
		}
	}
	assertInts(t, pool, "SELECT id FROM a ORDER BY id", []int{1, 2})
	assertInts(t, pool, "SELECT version FROM schema_migrations ORDER BY version", []int{1, 2})
}

// TestMigrateConcurrentRunners starts several runners at once. Each must
// succeed and every migration must apply once, even when the server's default
// isolation level would hide another runner's commit.
func TestMigrateConcurrentRunners(t *testing.T) {
	t.Parallel()
	for _, isolation := range []string{"read committed", "repeatable read", "serializable"} {
		t.Run(isolation, func(t *testing.T) {
			t.Parallel()
			// pgx sends unrecognized URL parameters as session settings.
			url := dbtest.WithSetting(t, dbtest.NewDatabase(t), "default_transaction_isolation", isolation)
			pool := dbtest.OpenPool(t, url)
			migrations := []database.Migration{
				database.NewMigration(1, "0001_a.sql", "CREATE TABLE a (id integer)"),
				database.NewMigration(2, "0002_b.sql", "INSERT INTO a VALUES (2)"),
			}
			const runners = 8
			errs := make(chan error, runners)
			var wg sync.WaitGroup
			for range runners {
				wg.Go(func() { errs <- database.RunMigrations(t.Context(), pool, migrations, discardLogger()) })
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil {
					t.Fatalf("concurrent migrate() error = %v", err)
				}
			}
			assertInts(t, pool, "SELECT id FROM a", []int{2})
			assertInts(t, pool, "SELECT version FROM schema_migrations ORDER BY version", []int{1, 2})
		})
	}
}

func TestMigrateRollsBackFailedFile(t *testing.T) {
	t.Parallel()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	good := database.NewMigration(1, "0001_a.sql", "CREATE TABLE a (id integer)")
	bad := database.NewMigration(2, "0002_b.sql", "INSERT INTO a VALUES (2); SELECT broken FROM nowhere;")
	err := database.RunMigrations(t.Context(), pool, []database.Migration{good, bad}, discardLogger())
	if err == nil || !strings.Contains(err.Error(), "0002_b.sql") {
		t.Fatalf("migrate() error = %v, want failure naming 0002_b.sql", err)
	}
	assertInts(t, pool, "SELECT count(*) FROM a", []int{0})
	assertInts(t, pool, "SELECT version FROM schema_migrations", []int{1})
}

func TestMigrateRefusesNewerSchema(t *testing.T) {
	t.Parallel()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	migrations := []database.Migration{database.NewMigration(1, "0001_a.sql", "SELECT 1")}
	if err := database.RunMigrations(t.Context(), pool, migrations, discardLogger()); err != nil {
		t.Fatalf("migrate() error = %v", err)
	}
	if _, err := pool.Exec(t.Context(), "INSERT INTO schema_migrations (version, name) VALUES (2, '0002_future.sql')"); err != nil {
		t.Fatalf("record future migration: %v", err)
	}
	err := database.RunMigrations(t.Context(), pool, migrations, discardLogger())
	if !errors.Is(err, database.ErrSchemaTooNew) {
		t.Fatalf("migrate() error = %v, want ErrSchemaTooNew", err)
	}
}

func TestMigrateRefusesDivergentHistory(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		recorded string
		want     string
	}{
		{name: "renamed file", recorded: "(1, '0001_other.sql')", want: `recorded as "0001_other.sql"`},
		{name: "missing version", recorded: "(2, '0002_b.sql')", want: "missing version 1"},
	}
	migrations := []database.Migration{
		database.NewMigration(1, "0001_a.sql", "SELECT 1"),
		database.NewMigration(2, "0002_b.sql", "SELECT 2"),
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
			if _, err := pool.Exec(t.Context(), `CREATE TABLE schema_migrations (
				version integer PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now());
				INSERT INTO schema_migrations (version, name) VALUES `+test.recorded); err != nil {
				t.Fatalf("seed schema_migrations: %v", err)
			}
			err := database.RunMigrations(t.Context(), pool, migrations, discardLogger())
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("migrate() error = %v, want %q", err, test.want)
			}
		})
	}
}

// TestMigrateRechecksHistoryEachStep simulates another runner recording
// history between this runner's steps: the first migration records the extra
// row itself, so the runner must notice it before its next step.
func TestMigrateRechecksHistoryEachStep(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		migrations []database.Migration
		wantErr    error
		wantText   string
	}{
		{
			name: "newer runner went ahead",
			migrations: []database.Migration{
				database.NewMigration(1, "0001_a.sql", "INSERT INTO schema_migrations (version, name) VALUES (2, '0002_future.sql')"),
			},
			wantErr: database.ErrSchemaTooNew,
		},
		{
			name: "different file recorded",
			migrations: []database.Migration{
				database.NewMigration(1, "0001_a.sql", "INSERT INTO schema_migrations (version, name) VALUES (2, '0002_bar.sql')"),
				database.NewMigration(2, "0002_foo.sql", "SELECT 2"),
			},
			wantText: `recorded as "0002_bar.sql"`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
			err := database.RunMigrations(t.Context(), pool, test.migrations, discardLogger())
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Fatalf("migrate() error = %v, want %v", err, test.wantErr)
			}
			if test.wantText != "" && (err == nil || !strings.Contains(err.Error(), test.wantText)) {
				t.Fatalf("migrate() error = %v, want %q", err, test.wantText)
			}
		})
	}
}

func TestMigrateEmbeddedSchema(t *testing.T) {
	t.Parallel()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	for range 2 {
		if err := database.Migrate(t.Context(), pool, discardLogger()); err != nil {
			t.Fatalf("Migrate() error = %v", err)
		}
	}
	migrations, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatalf("load embedded migrations: %v", err)
	}
	assertInts(t, pool, "SELECT max(version) FROM schema_migrations", []int{migrations[len(migrations)-1].Version()})
}

func TestOpenRejectsInvalidURLWithoutEchoingIt(t *testing.T) {
	t.Parallel()
	const secret = "hunter2"
	urls := []string{
		"postgres://user:" + secret + "@host:notaport/db",
		// An unescaped "/", "?", "#", or "@" in a user name or password
		// ends the user information early and moves the rest of the
		// password into the host list, database name, or query.
		"postgres://user:p@" + secret + "@127.0.0.1:55432/postgres",
		"postgres://user:@" + secret + "@127.0.0.1:55432/postgres",
		"postgres://user:Qx@" + secret + ",4nW8z@127.0.0.1:55432/fleet",
		"postgres://fleet@home:4821," + secret + "@127.0.0.1:55432/postgres?sslmode=disable",
		"postgres://user:4821/" + secret + "@127.0.0.1:55432/postgres",
		"postgres://user:/" + secret + "@127.0.0.1:55432/postgres",
		"postgresql://user:/" + secret + "?k@127.0.0.1:55432/postgres?sslmode=disable",
		"postgres://user:4821/" + secret + "?k=v@127.0.0.1:55432/postgres",
		"postgres://user:p@ss/" + secret + "?k=v@127.0.0.1:55432/postgres",
		"postgres://user:4821#" + secret + "@127.0.0.1:55432/postgres",
		// pgx recognizes a URL only by its exact lowercase scheme at the very
		// start, and parses anything else as keyword/value pairs: one with a
		// query would send its text, password included, as a setting name,
		// whatever the misspelling.
		"postgre://user:" + secret + "@127.0.0.1:1/postgres?sslmode=disable",
		"postgress://user:" + secret + "@127.0.0.1:1/postgres?sslmode=disable",
		"pgsql://user:" + secret + "@127.0.0.1:1/postgres?connect_timeout=1",
		"postgres:/user:" + secret + "@127.0.0.1:1/postgres?sslmode=disable",
		"postgresql:user:" + secret + "@127.0.0.1:1/postgres?sslmode=disable",
		"POSTGRES://user:" + secret + "@127.0.0.1:1/postgres?sslmode=disable",
		"Postgresql://user:" + secret + "@127.0.0.1:1/postgres?connect_timeout=1",
		"POSTGRES://user:p@" + secret + "@127.0.0.1:1/postgres",
		" postgres://user:" + secret + "@127.0.0.1:1/postgres?sslmode=disable",
		"\tpostgresql://user:" + secret + "@127.0.0.1:1/postgres",
	}
	openers := map[string]func(context.Context, string) (*pgxpool.Pool, error){
		"Open": database.Open, "OpenReadOnly": database.OpenReadOnly,
	}
	// Strings that parse but put a password fragment in the user, database,
	// or host fail to connect without repeating it.
	misquoted := []string{
		"host=127.0.0.1 port=1 user=u password=KqHmZpRx user=" + secret + " dbname=postgres connect_timeout=1",
		"postgres://127.0.0.1:1/postgres?user=u&password=KqHmZpRx&dbname=" + secret + "&connect_timeout=1",
	}
	for name, open := range openers {
		for _, dsn := range misquoted {
			_, err := open(t.Context(), dsn)
			if err == nil || errors.Is(err, database.ErrInvalidURL) || strings.Contains(err.Error(), secret) {
				t.Errorf("%s(misquoted %d-character string) error = %v, want a connection failure without the password", name, len(dsn), err)
			}
		}
		// Percent-encoded reserved characters are accepted, and so is a
		// keyword/value string with a URL as a value: these fail only when
		// connecting to a closed port.
		accepted := []string{
			"postgres://user:" + "p%2F%3F%23%40ss" + "@127.0.0.1:1/fleet%40home?connect_timeout=1&application_name=a%40b",
			"host=127.0.0.1 port=1 application_name=POSTGRES://x connect_timeout=1",
			"host=127.0.0.1 port=1 search_path=public shadetree.example_option=1 connect_timeout=1",
		}
		for _, dsn := range accepted {
			if _, err := open(t.Context(), dsn); err == nil || errors.Is(err, database.ErrInvalidURL) {
				t.Errorf("%s(%d-character accepted string) error = %v, want a connection failure", name, len(dsn), err)
			}
		}
		for _, url := range urls {
			_, err := open(t.Context(), url)
			if !errors.Is(err, database.ErrInvalidURL) {
				t.Errorf("%s(%d-character URL) error = %v, want ErrInvalidURL", name, len(url), err)
				continue
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s() error echoes the password: %v", name, err)
			}
		}
	}
}

// TestMigrateRefusesNilLogger checks that Migrate fails before any database
// work rather than panicking after the first migration commits.
func TestMigrateRefusesNilLogger(t *testing.T) {
	t.Parallel()
	db := &unusedBeginner{}
	err := database.Migrate(t.Context(), db, nil)
	if err == nil || !strings.Contains(err.Error(), "logger is nil") {
		t.Fatalf("Migrate(nil logger) error = %v, want a nil logger error", err)
	}
	if db.calls != 0 {
		t.Fatalf("Migrate(nil logger) began %d transactions, want 0", db.calls)
	}
}

// TestRedactsConnectionFailures checks that Migrate and Identity report a
// connection a pool fails to open by its cause alone. pgxpool.New connects
// lazily, so the closed port fails at the first query, as a reconnect would.
func TestRedactsConnectionFailures(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), "postgres://exampleuser@127.0.0.1:1/exampledb?connect_timeout=2")
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	t.Cleanup(pool.Close)
	tests := []struct {
		name string
		run  func(context.Context) error
		want string
	}{
		{
			name: "Migrate",
			run:  func(ctx context.Context) error { return database.Migrate(ctx, pool, discardLogger()) },
			want: "begin migration transaction: connect to database: ",
		},
		{
			name: "Identity",
			run: func(ctx context.Context) error {
				_, err := database.Identity(ctx, pool)
				return err
			},
			want: "identify database: connect to database: ",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			err := test.run(t.Context())
			if err == nil || !strings.HasPrefix(err.Error(), test.want) {
				t.Fatalf("error = %v, want prefix %q", err, test.want)
			}
			for _, part := range []string{"exampleuser", "exampledb", "127.0.0.1"} {
				if strings.Contains(err.Error(), part) {
					t.Fatalf("error = %q, repeats %q", err.Error(), part)
				}
			}
			var connectErr *pgconn.ConnectError
			if !errors.As(err, &connectErr) {
				t.Fatalf("errors.As(%v, *pgconn.ConnectError) = false", err)
			}
		})
	}
}

// unusedBeginner fails any attempt to begin a transaction and counts them.
type unusedBeginner struct{ calls int }

func (b *unusedBeginner) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) {
	b.calls++
	return nil, errors.New("unexpected BeginTx")
}

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func assertInts(t *testing.T, pool *pgxpool.Pool, query string, want []int) {
	t.Helper()
	rows, err := pool.Query(t.Context(), query)
	if err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	defer rows.Close()
	var got []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatalf("scan %q: %v", query, err)
		}
		got = append(got, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %q: %v", query, err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", query, got, want)
	}
}

// TestMigration0003KeepsLinesWithoutAUnit applies 0003 to a database already
// holding a line whose unit is NULL, as 0002 allowed, and checks that the
// line survives with an empty unit.
func TestMigration0003KeepsLinesWithoutAUnit(t *testing.T) {
	t.Parallel()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	migrations, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil || len(migrations) < 3 {
		t.Fatalf("load embedded migrations: %d, %v", len(migrations), err)
	}
	if err := database.RunMigrations(t.Context(), pool, migrations[:2], discardLogger()); err != nil {
		t.Fatalf("migrate to 2: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO vehicles (id, name, distance_unit, volume_unit) OVERRIDING SYSTEM VALUE VALUES (1, 'Example', 'mi', 'us_gal');
		INSERT INTO work_records (id, vehicle_id) OVERRIDING SYSTEM VALUE VALUES (1, 1);
		INSERT INTO work_record_lines (work_record_id, unit) VALUES (1, NULL), (1, 'qt')`); err != nil {
		t.Fatalf("seed lines: %v", err)
	}
	if err := database.RunMigrations(t.Context(), pool, migrations[:3], discardLogger()); err != nil {
		t.Fatalf("migrate to 3: %v", err)
	}
	rows, err := pool.Query(t.Context(), `SELECT unit FROM work_record_lines ORDER BY id`)
	if err != nil {
		t.Fatalf("read lines: %v", err)
	}
	units, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(units) != 2 || units[0] != "" || units[1] != "qt" {
		t.Fatalf("units after 0003 = %q, %v; want \"\" and qt", units, err)
	}
}
