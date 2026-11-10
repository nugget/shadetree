package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

// lubeLoggerSource is a minimal synthetic LubeLogger database: one vehicle
// with one directly entered fill and one copy made by the Road Trip sync tool.
const lubeLoggerSource = `CREATE SCHEMA app;
CREATE TABLE app.vehicles (id integer PRIMARY KEY, data jsonb NOT NULL);
CREATE TABLE app.gasrecords (id integer PRIMARY KEY, vehicleid integer NOT NULL, data jsonb NOT NULL);
INSERT INTO app.vehicles VALUES (1, '{"Year": 2001, "Make": "Example", "Model": "Coupe"}');
INSERT INTO app.gasrecords VALUES
	(1, 1, '{"Date": "2024-01-02T00:00:00", "Mileage": 500, "Gallons": 9.5, "Cost": 30.01, "IsFillToFull": true, "Notes": ""}'),
	(2, 1, '{"Date": "2024-01-09T00:00:00", "Mileage": 800, "Gallons": 9, "Cost": 30, "IsFillToFull": true,
		"Notes": "9.00 gallons @ $3.33 from Example Fuel"}')`

func TestImportLubeLogger(t *testing.T) {
	t.Parallel()
	sourceURL := newLubeLoggerSource(t)
	targetURL := dbtest.NewDatabase(t)
	env := map[string]string{
		config.DatabaseURLEnv: targetURL,
		config.TimezoneEnv:    "America/Chicago",
		lubeLoggerURLEnv:      sourceURL,
	}
	want := `VEHICLE             FILLS  GALLONS  COST   SYNCED COPIES SKIPPED
2001 Example Coupe  1      9.5000   30.01  1
Totals: vehicles 1, fills 1, synced copies skipped 1.
`
	for run := range 2 {
		var output, diagnostics bytes.Buffer
		if err := runme(t.Context(), &output, &diagnostics, []string{"import", "lubelogger"}, mapEnv(env)); err != nil {
			t.Fatalf("run %d: runme() error = %v; diagnostics: %s", run, err, diagnostics.String())
		}
		if output.String() != want {
			t.Fatalf("run %d: output =\n%s\nwant\n%s", run, output.String(), want)
		}
		// The fill's date is midnight in SHADETREE_TIMEZONE.
		var filledAt string
		if err := dbtest.OpenPool(t, targetURL).QueryRow(t.Context(),
			`SELECT to_char(filled_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') FROM fuel_logs`).Scan(&filledAt); err != nil {
			t.Fatalf("run %d: read imported fill: %v", run, err)
		}
		if filledAt != "2024-01-02T06:00:00Z" {
			t.Fatalf("run %d: filled_at = %s, want 2024-01-02T06:00:00Z", run, filledAt)
		}
	}
}

// TestImportLubeLoggerRefusesMistakenURLs checks that a source URL naming the
// Shadetree database, or URLs swapped between the two settings, fail before
// any Shadetree table is created.
func TestImportLubeLoggerRefusesMistakenURLs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		urls    func(t *testing.T) (target, source string)
		wantErr string
	}{
		{
			name: "same database",
			urls: func(t *testing.T) (string, string) {
				url := newLubeLoggerSource(t)
				// Another spelling of the same database must be caught too.
				return url, dbtest.WithSetting(t, url, "application_name", "other")
			},
			wantErr: "same database",
		},
		{
			name: "swapped",
			urls: func(t *testing.T) (string, string) {
				return newLubeLoggerSource(t), dbtest.NewDatabase(t)
			},
			wantErr: `relation "app.vehicles" does not exist`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			target, source := test.urls(t)
			env := map[string]string{config.DatabaseURLEnv: target, config.TimezoneEnv: "UTC", lubeLoggerURLEnv: source}
			var output, diagnostics bytes.Buffer
			err := runme(t.Context(), &output, &diagnostics, []string{"import", "lubelogger"}, mapEnv(env))
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("runme() error = %v, want %q", err, test.wantErr)
			}
			var migrated bool
			if err := dbtest.OpenPool(t, target).QueryRow(t.Context(),
				`SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&migrated); err != nil {
				t.Fatalf("check for migrations: %v", err)
			}
			if migrated {
				t.Fatal("refused import still migrated the target database")
			}
		})
	}
}

func TestImportLubeLoggerConfiguration(t *testing.T) {
	t.Parallel()
	const secret = "hunter2"
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{
			name:    "missing source",
			env:     map[string]string{config.DatabaseURLEnv: "postgres://u:" + secret + "@127.0.0.1:1/x", config.TimezoneEnv: "UTC"},
			wantErr: lubeLoggerURLEnv + " is required",
		},
		{
			name:    "missing timezone",
			env:     map[string]string{config.DatabaseURLEnv: "postgres://u:" + secret + "@127.0.0.1:1/x", lubeLoggerURLEnv: "postgres://u@127.0.0.1:1/y"},
			wantErr: config.TimezoneEnv + " is required",
		},
		{
			name: "invalid source URL",
			env: map[string]string{config.DatabaseURLEnv: dbtest.NewDatabase(t), config.TimezoneEnv: "UTC",
				lubeLoggerURLEnv: "postgres://u:" + secret + "@host:notaport/db"},
			wantErr: "open LubeLogger database: parse database URL",
		},
		{
			name: "unescaped slash in source password",
			env: map[string]string{config.DatabaseURLEnv: dbtest.NewDatabase(t), config.TimezoneEnv: "UTC",
				lubeLoggerURLEnv: "postgres://u:/" + secret + "@127.0.0.1:55432/postgres"},
			wantErr: "open LubeLogger database: parse database URL",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var output, diagnostics bytes.Buffer
			err := runme(context.Background(), &output, &diagnostics, []string{"import", "lubelogger"}, mapEnv(test.env))
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("runme() error = %v, want %q", err, test.wantErr)
			}
			if strings.Contains(diagnostics.String(), secret) {
				t.Fatalf("diagnostics echo a password: %s", diagnostics.String())
			}
		})
	}
}

// newLubeLoggerSource creates a database holding lubeLoggerSource and returns
// its URL.
func newLubeLoggerSource(t *testing.T) string {
	t.Helper()
	url := dbtest.NewDatabase(t)
	if _, err := dbtest.OpenPool(t, url).Exec(t.Context(), lubeLoggerSource); err != nil {
		t.Fatalf("create LubeLogger source: %v", err)
	}
	return url
}

func mapEnv(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}
