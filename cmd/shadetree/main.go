// Command shadetree serves the garage's pages, imports fuel history, and
// reports its build identity.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"slices"
	"syscall"

	// Embedded zone data lets SHADETREE_TIMEZONE resolve in minimal images.
	_ "time/tzdata"
)

// main binds process inputs and confines process exit to the OS boundary.
// An interrupt or SIGTERM cancels the command's context.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := runme(ctx, os.Stdout, os.Stderr, os.Args[1:], os.Getenv)
	stop()
	if err != nil {
		os.Exit(1)
	}
}

// runme drives the command with injected arguments, streams, environment, and
// cancellation. It renders diagnostics to stderr and returns errors without
// exiting the process.
func runme(ctx context.Context, stdout, stderr io.Writer, args []string, getenv func(string) string) error {
	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	if err := runCommand(ctx, args, stdout, logger, getenv); err != nil {
		logger.ErrorContext(ctx, "command failed", "error", err)
		return err
	}
	return nil
}

const usage = "usage: shadetree version | shadetree serve | shadetree import lubelogger | shadetree import roadtrip -vehicles MAPPING.json EXPORT.csv [EXPORT.csv ...]"

func runCommand(ctx context.Context, args []string, output io.Writer, logger *slog.Logger, getenv func(string) string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("command canceled: %w", err)
	}
	switch {
	case slices.Equal(args, []string{"version"}):
		if err := json.NewEncoder(output).Encode(buildIdentity()); err != nil {
			return fmt.Errorf("write build identity: %w", err)
		}
		return nil
	case slices.Equal(args, []string{"serve"}):
		return serve(ctx, logger, getenv)
	case slices.Equal(args, []string{"import", "lubelogger"}):
		return importLubeLogger(ctx, output, logger, getenv)
	case len(args) >= 2 && args[0] == "import" && args[1] == "roadtrip":
		return importRoadTrip(ctx, args[2:], output, logger, getenv)
	default:
		return errors.New(usage)
	}
}

// version and revision are set with -ldflags "-X main.version=... -X
// main.revision=..." by builds without VCS metadata, such as the image.
var version, revision string

type identity struct {
	Version   string `json:"version"`
	GoVersion string `json:"go_version"`
	Revision  string `json:"revision,omitempty"`
	Modified  bool   `json:"modified"`
}

// buildIdentity reports the module build information, overridden by the
// version and revision set at link time.
func buildIdentity() identity {
	result := moduleIdentity()
	if version != "" {
		result.Version = version
	}
	if revision != "" {
		result.Revision = revision
	}
	return result
}

func moduleIdentity() identity {
	result := identity{Version: "dev", GoVersion: runtime.Version()}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return result
	}
	if info.Main.Version != "" && info.Main.Version != "(devel)" {
		result.Version = info.Main.Version
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			result.Revision = setting.Value
		case "vcs.modified":
			result.Modified = setting.Value == "true"
		}
	}
	return result
}
