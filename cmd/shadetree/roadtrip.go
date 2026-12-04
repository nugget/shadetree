package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/roadtrip"
)

// importRoadTrip runs `import roadtrip` with the arguments after its name:
// in one transaction it replaces all of Shadetree's Road Trip fuel with the
// given exports, one CSV file per vehicle, then writes per-vehicle totals and
// the MPG check to output. It reads every file before connecting, so a bad
// file changes nothing. It never migrates: the vehicles it fills were entered
// through a server, which migrated the database already, and a newer binary
// run against a deployed database must not migrate it ahead of that server.
func importRoadTrip(ctx context.Context, args []string, output io.Writer, getenv func(string) string) error {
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
	mapping, err := readFile(*mappingPath, "vehicle mapping", roadtrip.ReadMapping)
	if err != nil {
		return err
	}
	exports := make([]roadtrip.Export, 0, flags.NArg())
	for _, path := range flags.Args() {
		export, err := readFile(path, "Road Trip export", func(r io.Reader) (roadtrip.Export, error) { return roadtrip.Parse(r, cfg.Location) })
		if err != nil {
			return err
		}
		exports = append(exports, export)
	}
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open Shadetree database: %w", err)
	}
	defer pool.Close()
	if err := database.RequireCurrent(ctx, pool); err != nil {
		return err
	}
	report, err := roadtrip.Import(ctx, pool, mapping, exports)
	if err != nil {
		return err
	}
	return report.Write(output)
}

// readFile opens path, decodes it with read, and closes it. Every error it
// returns starts with "<path>: ". An open or close failure follows that with
// "open <kind>: " or "close <kind>: " and the cause, such as "no such file or
// directory", so the operator learns what the file was for; a close failure
// is joined to any read error. A read error follows the path unchanged, since
// read's errors already say what they were decoding. errors.Is still reaches
// the cause, such as [fs.ErrNotExist].
func readFile[T any](path, kind string, read func(io.Reader) (T, error)) (value T, err error) {
	file, err := os.Open(path) //nolint:gosec // G304: the operator names the files to import.
	if err != nil {
		return value, fmt.Errorf("%s: open %s: %w", path, kind, pathCause(err))
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("%s: close %s: %w", path, kind, pathCause(closeErr)))
		}
	}()
	value, err = read(file)
	if err != nil {
		return value, fmt.Errorf("%s: %w", path, err)
	}
	return value, nil
}

// pathCause unwraps an *[fs.PathError], whose text repeats the path that
// readFile already leads with, to its underlying cause.
func pathCause(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}
