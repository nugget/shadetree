// Command shadetree reports the build identity of the rewrite.
//
// Run shadetree version to write one JSON object to standard output.
// This command reads no configuration and never opens a database.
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
	"slices"
	"syscall"

	"github.com/nugget/shadetree/internal/buildinfo"
)

// main binds process inputs and confines process exit to the OS boundary.
// An interrupt or SIGTERM cancels the command's context. It exits with status
// 1 after runme has logged a failure; stop runs first because os.Exit skips
// deferred calls.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := runme(ctx, os.Stdout, os.Stderr, os.Args[1:], os.Getenv)
	stop()
	if err != nil {
		os.Exit(1)
	}
}

// runme drives the command with injected arguments, streams, environment, and
// cancellation, so tests can run it without touching process globals. args
// excludes the program name. The command's result goes to stdout and JSON
// slog events to stderr. On failure it logs exactly one "command failed" event
// and returns that same error; it never exits the process.
func runme(ctx context.Context, stdout, stderr io.Writer, args []string, _ func(string) string) error {
	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	if err := runCommand(ctx, args, stdout); err != nil {
		logger.ErrorContext(ctx, "command failed", "error", err)
		return err
	}
	return nil
}

const usage = "usage: shadetree version"

func runCommand(ctx context.Context, args []string, output io.Writer) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("command canceled: %w", err)
	}
	if !slices.Equal(args, []string{"version"}) {
		return errors.New(usage)
	}
	if err := json.NewEncoder(output).Encode(buildinfo.Read()); err != nil {
		return fmt.Errorf("write build identity: %w", err)
	}
	return nil
}
