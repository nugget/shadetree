package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/lubelogger"
)

// lubeLoggerURLEnv names the connection URL of a database restored from a
// LubeLogger dump, which `import lubelogger` reads.
const lubeLoggerURLEnv = "SHADETREE_LUBELOGGER_DATABASE_URL"

// importLubeLogger runs `import lubelogger`: in one transaction it upserts
// the source's vehicles and replaces the LubeLogger fuel imported before with
// the source's directly entered fills, then writes the per-vehicle report to
// output. The source pool is read-only, and nothing in the target changes
// until the source has been checked and read in full.
func importLubeLogger(ctx context.Context, output io.Writer, logger *slog.Logger, getenv func(string) string) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	sourceURL := getenv(lubeLoggerURLEnv)
	if sourceURL == "" {
		return fmt.Errorf("%s is required", lubeLoggerURLEnv)
	}
	target, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open Shadetree database: %w", err)
	}
	defer target.Close()
	source, err := database.OpenReadOnly(ctx, sourceURL)
	if err != nil {
		return fmt.Errorf("open LubeLogger database: %w", err)
	}
	defer source.Close()
	// Check and read the source before migrating, so a URL that names the
	// Shadetree database as the source, or swaps the two, fails before
	// Shadetree's tables are added to the LubeLogger database.
	if err := requireDistinct(ctx, source, target); err != nil {
		return err
	}
	snap, err := lubelogger.Read(ctx, source, cfg.Location)
	if err != nil {
		return err
	}
	if err := database.Migrate(ctx, target, logger); err != nil {
		return err
	}
	report, err := lubelogger.Import(ctx, target, snap)
	if err != nil {
		return err
	}
	return report.Write(output)
}

// requireDistinct refuses a LubeLogger source that is the Shadetree database.
// It compares [database.Identity] rather than URLs, so another spelling of the
// same database is caught, and its error names the settings, never the URLs.
func requireDistinct(ctx context.Context, source, target *pgxpool.Pool) error {
	sourceID, err := database.Identity(ctx, source)
	if err != nil {
		return fmt.Errorf("check LubeLogger database: %w", err)
	}
	targetID, err := database.Identity(ctx, target)
	if err != nil {
		return fmt.Errorf("check Shadetree database: %w", err)
	}
	if sourceID == targetID {
		return errors.New(lubeLoggerURLEnv + " and " + config.DatabaseURLEnv + " name the same database")
	}
	return nil
}
