package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

// roadTripExport is a minimal synthetic Road Trip export with two full fills.
const roadTripExport = `ROAD TRIP CSV ",."
Version,Language
1500,en

FUEL RECORDS
Odometer (mi),Trip Distance,Date,Fill Amount,Fill Units,Price per Unit,Total Price,Partial Fill,MPG,Note,Octane,Location,Payment,Conditions,Reset,Categories,Flags,Currency Code,Currency Rate,Latitude,Longitude,ID,Trip Comp Fuel Economy,Trip Comp Avg. Speed,Trip Comp Temperature,Trip Comp Drive Time,Tank Number
1000,,2024-1-2 7:30,10,Gal,3,30,,,,,,,,Reset,,,,,,,1,,,,,
1300,300,2024-1-9,10,Gal,3,30.01,,30,,,,,,,,,,,,,2,,,,,

VEHICLE
Name,Odometer,Units,Notes,Tank Capacity,Tank Units,Home Currency,Flags,IconID,FuelUnits,TripComp Units,TripComp Speed,TripComp Temperature,TripComp Time Enabled,Odometer Shift
Test Car,1300,MPG,,,,,,,0,,,,,
`

func TestImportRoadTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return path
	}
	// The vehicle was entered through a server, which migrated the database.
	targetURL := dbtest.NewDatabase(t)
	pool := dbtest.OpenPool(t, targetURL)
	if err := database.Migrate(t.Context(), pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var id int64
	if err := pool.QueryRow(t.Context(), `INSERT INTO vehicles (name, distance_unit, volume_unit)
		VALUES ('Test Car', 'mi', 'us_gal') RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("add vehicle: %v", err)
	}
	mapping := write("vehicles.json", fmt.Sprintf(`{"Test Car": %d}`, id))
	exportPath := write("Test Car.csv", roadTripExport)
	env := mapEnv(map[string]string{config.DatabaseURLEnv: targetURL, config.TimezoneEnv: "America/Chicago"})
	want := `ROAD TRIP VEHICLE  SHADETREE VEHICLE  FILLS  GALLONS  COST   MPG CHECKED  MPG DIFFERENT
Test Car           Test Car           2      20.0000  60.01  1            0
Totals: vehicles 1, fills 2, MPG checked 1, MPG different 0.
`
	for run := range 2 {
		var output, diagnostics bytes.Buffer
		err := runme(t.Context(), &output, &diagnostics, []string{"import", "roadtrip", "-vehicles", mapping, exportPath}, env)
		if err != nil {
			t.Fatalf("run %d: runme() error = %v; diagnostics: %s", run, err, diagnostics.String())
		}
		if output.String() != want {
			t.Fatalf("run %d: output =\n%s\nwant\n%s", run, output.String(), want)
		}
	}
	// A naive Road Trip time is read in SHADETREE_TIMEZONE.
	var filledAt string
	if err := pool.QueryRow(t.Context(),
		`SELECT to_char(min(filled_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') FROM fuel_logs`).Scan(&filledAt); err != nil {
		t.Fatalf("read imported fill: %v", err)
	}
	if filledAt != "2024-01-02T13:30:00Z" {
		t.Fatalf("first fill filled_at = %s, want 2024-01-02T13:30:00Z", filledAt)
	}
}

// TestImportRoadTripNeverMigrates checks that the import refuses a database
// that a server hasn't migrated to this binary's schema, and leaves it as it
// was, so a newer build never migrates a deployed database ahead of its
// server.
func TestImportRoadTripNeverMigrates(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mapping := filepath.Join(dir, "vehicles.json")
	exportPath := filepath.Join(dir, "Test Car.csv")
	if err := os.WriteFile(mapping, []byte(`{"Test Car": 1}`), 0o600); err != nil {
		t.Fatalf("write mapping: %v", err)
	}
	if err := os.WriteFile(exportPath, []byte(roadTripExport), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}
	targetURL := dbtest.NewDatabase(t)
	env := mapEnv(map[string]string{config.DatabaseURLEnv: targetURL, config.TimezoneEnv: "UTC"})
	var output, diagnostics bytes.Buffer
	err := runme(t.Context(), &output, &diagnostics, []string{"import", "roadtrip", "-vehicles", mapping, exportPath}, env)
	if !errors.Is(err, database.ErrSchemaBehind) {
		t.Fatalf("runme() error = %v, want %v", err, database.ErrSchemaBehind)
	}
	var tables int
	if err := dbtest.OpenPool(t, targetURL).QueryRow(t.Context(),
		`SELECT count(*) FROM pg_tables WHERE schemaname = 'public'`).Scan(&tables); err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tables != 0 {
		t.Fatalf("the refused import left %d tables, want none", tables)
	}
}

func TestImportRoadTripArguments(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mapping := filepath.Join(dir, "vehicles.json")
	if err := os.WriteFile(mapping, []byte(`{"Test Car": 1}`), 0o600); err != nil {
		t.Fatalf("write mapping: %v", err)
	}
	notExport := filepath.Join(dir, "notes.csv")
	if err := os.WriteFile(notExport, []byte("a,b\n"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	badMapping := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badMapping, []byte(`["Test Car"]`), 0o600); err != nil {
		t.Fatalf("write bad mapping: %v", err)
	}
	missingMapping := filepath.Join(dir, "none.json")
	missingExport := filepath.Join(dir, "none.csv")
	env := mapEnv(map[string]string{config.DatabaseURLEnv: "postgres://u@127.0.0.1:1/x", config.TimezoneEnv: "UTC"})
	tests := []struct {
		name string
		args []string
		// wantPrefix starts the error, so it shows that no context precedes
		// a file's path.
		wantPrefix string
		// wantIs, when set, must be in the error's chain.
		wantIs error
	}{
		{name: "no mapping", args: []string{notExport}, wantPrefix: "usage:"},
		{name: "no exports", args: []string{"-vehicles", mapping}, wantPrefix: "usage:"},
		{name: "unknown flag", args: []string{"-mapping", mapping, notExport}, wantPrefix: "flag provided but not defined"},
		{
			name:       "missing mapping file",
			args:       []string{"-vehicles", missingMapping, notExport},
			wantPrefix: missingMapping + ": open vehicle mapping: ",
			wantIs:     fs.ErrNotExist,
		},
		{
			// ReadMapping's own context is not repeated.
			name:       "invalid mapping file",
			args:       []string{"-vehicles", badMapping, notExport},
			wantPrefix: badMapping + ": read vehicle mapping: ",
		},
		{
			name:       "missing export",
			args:       []string{"-vehicles", mapping, missingExport},
			wantPrefix: missingExport + ": open Road Trip export: ",
			wantIs:     fs.ErrNotExist,
		},
		{name: "not an export", args: []string{"-vehicles", mapping, notExport}, wantPrefix: notExport + ": not a Road Trip CSV export"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var output, diagnostics bytes.Buffer
			err := runme(context.Background(), &output, &diagnostics, append([]string{"import", "roadtrip"}, test.args...), env)
			if err == nil || !strings.HasPrefix(err.Error(), test.wantPrefix) {
				t.Fatalf("runme() error = %v, want prefix %q", err, test.wantPrefix)
			}
			if strings.Count(err.Error(), "vehicle mapping") > 1 {
				t.Fatalf("runme() error = %v repeats its context", err)
			}
			if test.wantIs != nil && !errors.Is(err, test.wantIs) {
				t.Fatalf("runme() error = %v, want %v in its chain", err, test.wantIs)
			}
		})
	}
}
