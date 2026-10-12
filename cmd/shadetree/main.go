// Command shadetree reports build identity during the service bootstrap.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
)

// main binds process inputs and confines process exit to the OS boundary.
func main() {
	if err := runme(context.Background(), os.Stdout, os.Stderr, os.Args[1:]); err != nil {
		os.Exit(1)
	}
}

// runme drives the command with injected arguments, streams, and cancellation.
// It renders diagnostics to stderr and returns errors without exiting the process.
func runme(ctx context.Context, stdout, stderr io.Writer, args []string) error {
	if err := runCommand(ctx, args, stdout); err != nil {
		logger := slog.New(slog.NewJSONHandler(stderr, nil))
		logger.ErrorContext(ctx, "command failed", "error", err)
		return err
	}
	return nil
}

func runCommand(ctx context.Context, args []string, output io.Writer) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("command canceled: %w", err)
	}
	if len(args) != 1 || args[0] != "version" {
		return errors.New("usage: shadetree version")
	}
	if err := json.NewEncoder(output).Encode(buildIdentity()); err != nil {
		return fmt.Errorf("write build identity: %w", err)
	}
	return nil
}

type identity struct {
	Version   string `json:"version"`
	GoVersion string `json:"go_version"`
	Revision  string `json:"revision,omitempty"`
	Modified  bool   `json:"modified"`
}

func buildIdentity() identity {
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
