package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/roadtrip"
)

// importRoadTrip runs `import roadtrip` with the arguments after its name:
// in one transaction it replaces all of Shadetree's Road Trip fuel with the
// given exports, one CSV file per vehicle, then writes per-vehicle totals and
// the MPG check to output. It reads every file before connecting, so a bad
// file changes nothing.
func importRoadTrip(ctx context.Context, args []string, output io.Writer, logger *slog.Logger, getenv func(string) string) error {
	flags := flag.NewFlagSet("import roadtrip", flag.ContinueOnError)
	// The flag package would print its own usage text to os.Stderr; parse
	// errors are returned instead and reach stderr as the one JSON event.
	flags.SetOutput(io.Discard)
	mappingPath := flags.String("vehicles", "", "vehicle mapping file")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%w; %s", err, usage)
	}
	if *mappingPath == "" || flags.NArg() == 0 {
		return errors.New(usage)
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	mapping, err := readFile(*mappingPath, roadtrip.ReadMapping)
	if err != nil {
		return err
	}
	exports := make([]roadtrip.Export, 0, flags.NArg())
	for _, path := range flags.Args() {
		export, err := readFile(path, func(r io.Reader) (roadtrip.Export, error) { return roadtrip.Parse(r, cfg.Location) })
		if err != nil {
			return fmt.Errorf("read Road Trip export %w", err)
		}
		exports = append(exports, export)
	}
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open Shadetree database: %w", err)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool, logger); err != nil {
		return err
	}
	report, err := roadtrip.Import(ctx, pool, mapping, exports)
	if err != nil {
		return err
	}
	return report.Write(output)
}

// readFile opens path, decodes it with read, and closes it. A read error is
// prefixed with path and a close error is joined as "close <path>: ..."; an
// open error is the *os.PathError, which already names path.
func readFile[T any](path string, read func(io.Reader) (T, error)) (value T, err error) {
	file, err := os.Open(path) //nolint:gosec // G304: the operator names the files to import.
	if err != nil {
		return value, err
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close %s: %w", path, closeErr))
		}
	}()
	value, err = read(file)
	if err != nil {
		return value, fmt.Errorf("%s: %w", path, err)
	}
	return value, nil
}
