// Command shadetree serves the local fleet API and administers a fresh archive.
//
// Run shadetree version for the build identity without configuration. Use
// start to migrate and serve with one application login. Use migrate and
// serve separately to control the upgrade or withhold owner access at runtime.
// Use health to probe the local server and its database connection.
// Use user add to provision an account and user set-role to change its access.
// Token issuance and passkey invitations or recovery print a secret.
// Keep its output private.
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
	"strings"
	"syscall"
	_ "time/tzdata" // Keep named observation zones available in minimal images.

	"github.com/nugget/shadetree/internal/buildinfo"
)

// main binds process inputs and confines process exit to the OS boundary.
// An interrupt or SIGTERM cancels the command's context.
func main() {
	if err := clearPostgresEnv(os.Environ(), os.Unsetenv); err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("command failed", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := runme(ctx, os.Stdout, os.Stderr, os.Args[1:], os.Getenv)
	stop()
	if err != nil {
		os.Exit(1)
	}
}

// pgx reads PG* directly from the process, bypassing runme's getenv.
// Drop these defaults once at startup, before any command can open a pool.
func clearPostgresEnv(env []string, unset func(string) error) error {
	for _, entry := range env {
		if !strings.HasPrefix(entry, "PG") {
			continue
		}
		name, _, _ := strings.Cut(entry, "=")
		if err := unset(name); err != nil {
			return errors.New("cannot clear inherited PostgreSQL settings")
		}
	}
	return nil
}

// runme drives the command with injected arguments, streams, environment, and
// cancellation, so tests can run it without touching process globals. args
// excludes the program name. The command's result goes to stdout and JSON
// slog events to stderr. On failure it logs exactly one "command failed" event
// and returns that same error; it never exits the process.
func runme(ctx context.Context, stdout, stderr io.Writer, args []string, getenv func(string) string) error {
	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	if err := runCommand(ctx, args, stdout, logger, getenv); err != nil {
		logger.ErrorContext(ctx, "command failed", "error", err)
		return err
	}
	return nil
}

const usage = "usage: shadetree version | start | health | migrate | user add USER [--viewer|--member|--admin] | user set-role USER (--viewer|--member|--admin) | passkey invite USER | passkey recover USER | passkey revoke-link ID | token issue USER NAME [EXPIRY] | token revoke ID | serve"

func runCommand(ctx context.Context, args []string, output io.Writer, logger *slog.Logger, getenv func(string) string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("command canceled: %w", err)
	}
	switch {
	case len(args) == 1 && args[0] == "version":
		if err := json.NewEncoder(output).Encode(buildinfo.Read()); err != nil {
			return fmt.Errorf("write build identity: %w", err)
		}
		return nil
	case len(args) == 1 && (args[0] == "start" || args[0] == "serve"):
		return serve(ctx, logger, getenv, args[0] == "start")
	case len(args) == 1 && args[0] == "health":
		return health(ctx, getenv)
	case len(args) == 1 && args[0] == "migrate":
		return migrate(ctx, logger, getenv)
	case len(args) >= 2 && args[0] == "user" && (args[1] == "add" || args[1] == "set-role"):
		return saveUser(ctx, args[1:], output, getenv)
	case len(args) == 3 && args[0] == "passkey":
		return enrollment(ctx, args[1], args[2], output, getenv)
	case len(args) >= 2 && args[0] == "token":
		return token(ctx, args[1:], output, getenv)
	default:
		return errors.New(usage)
	}
}
