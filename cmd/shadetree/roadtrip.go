package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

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
	mapping, err := readFile(*mappingPath, "vehicle mapping", roadtrip.ReadMapping)
	if err != nil {
		return err
	}
	paths, err := exportPaths(flags.Args())
	if err != nil {
		return err
	}
	exports := make([]roadtrip.Export, 0, len(paths))
	for _, path := range paths {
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
	if err := database.Migrate(ctx, pool, logger); err != nil {
		return err
	}
	report, err := roadtrip.Import(ctx, pool, mapping, exports)
	if err != nil {
		return err
	}
	return report.Write(output)
}

// exportPaths expands each argument that is a directory into the .csv files
// directly inside it, in name order, so the command works where no shell
// expands wildcards, such as through `docker exec`. A directory's name is read
// literally, never as a pattern. Any other argument, including one that cannot
// be examined, passes through unchanged, so [readFile] reports why it cannot
// be opened. Like readFile's, every error starts with "<directory>: ".
func exportPaths(args []string) ([]string, error) {
	var paths []string
	for _, arg := range args {
		info, err := os.Stat(arg)
		if err != nil || !info.IsDir() {
			paths = append(paths, arg)
			continue
		}
		entries, err := os.ReadDir(arg)
		if err != nil {
			return nil, fmt.Errorf("%s: list Road Trip exports: %w", arg, pathCause(err))
		}
		found := len(paths)
		for _, entry := range entries {
			if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".csv") {
				paths = append(paths, filepath.Join(arg, entry.Name()))
			}
		}
		if len(paths) == found {
			return nil, fmt.Errorf("%s: directory holds no .csv files", arg)
		}
	}
	return paths, nil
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
