// Command shadetree imports a garage's fuel history into PostgreSQL, serves
// the fleet list, each vehicle's fuel log, and a token-protected JSON API,
// manages the users and API tokens, and reports its build identity.
//
// Usage:
//
//	shadetree version
//	shadetree serve
//	shadetree health
//	shadetree import lubelogger
//	shadetree import roadtrip -vehicles MAPPING.json EXPORT.csv [EXPORT.csv ...]
//	shadetree user add [-admin] [-name NAME] USERNAME
//	shadetree user list
//	shadetree user disable USERNAME
//	shadetree user revoke-all
//	shadetree token create -name NAME [-expires 90d] USERNAME
//	shadetree token list [USERNAME]
//	shadetree token revoke TOKEN_ID
//
// Flags come before the other arguments.
// Any other arguments, including extra ones, are a usage error.
//
// # Commands
//
// version writes one JSON object to standard output: "version" (the version
// set at link time, else the module version the go command stamped, else
// "dev"), "go_version", "revision" (the revision set at link time, else the
// VCS revision, omitted when unknown), and "modified" (whether the build's
// working tree had uncommitted changes). The release image sets the version
// and revision at link time. It reads no configuration.
//
// serve applies pending migrations, then serves the fleet list and each
// vehicle's fuel log, with MPG, and the JSON API under /api/, over HTTP on
// SHADETREE_LISTEN. The pages have no sign-in, so that address must be a
// loopback IP address and port, and the pages answer only requests whose Host
// is localhost or a loopback IP address. When SHADETREE_API_LISTEN is set,
// serve also listens there and answers only the API, whose every request must
// carry a valid API token; see package [github.com/nugget/shadetree/internal/api].
// It serves until interrupted, then gives requests in progress up to 10
// seconds to finish. It exits with status 0 when they all finish in time;
// otherwise it closes their connections and fails with a "shut down" error.
//
// health asks the server that serve runs on SHADETREE_LISTEN for GET
// /healthz, waits at most 4 seconds, and succeeds, writing "ok" to standard
// output, only when the answer is 200, which means the database answers. It
// is the deployment stack's container health check, since the image has no
// shell or HTTP client of its own. It uses only SHADETREE_LISTEN, though it
// refuses any invalid setting that serve would refuse.
//
// import lubelogger reads vehicles and directly entered fuel from the
// database at SHADETREE_LUBELOGGER_DATABASE_URL, a restored LubeLogger dump
// that it opens read-only. It refuses a source that is the Shadetree database
// before migrating anything, and reads the whole source before writing, so a
// record Shadetree cannot represent, such as an electric vehicle, changes
// nothing. It then, in one transaction, upserts the vehicles, which are never
// deleted, and replaces the LubeLogger fuel it imported before. Fuel copied in
// by the Road Trip sync tool is skipped and counted.
//
// import roadtrip replaces all Road Trip fuel, in one transaction, with the
// fills of one Road Trip CSV export per vehicle. The -vehicles flag names the
// vehicle mapping file, a JSON object from each Road Trip vehicle name to a
// LubeLogger vehicle ID or "roadtrip-only", such as
//
//	{"Test Roadster": 1, "Old Hatch": "roadtrip-only"}
//
// The mapping must list exactly the vehicles the exports name, each once. The
// flag must come before the exports; any argument after the first export is
// read as another export's path. Every file is read before the database is
// opened, so an unreadable or invalid file changes nothing. Run import
// lubelogger first when the mapping names LubeLogger vehicles; a
// "roadtrip-only" vehicle is upserted under its Road Trip name.
//
// Each import writes a per-vehicle table of fills, gallons, and cost to
// standard output for reconciling with its source; Road Trip's also counts the
// fills whose MPG was checked against Road Trip's and lists those that differ.
// The report is written after the import commits; any earlier failure leaves
// the imported rows unchanged. Against otherwise unchanged data, a re-run with
// the same input leaves the same vehicles, fills, and report; only fill IDs and
// the timestamps of the rows it rewrites change. Rows not imported from that source are never touched.
//
// user and token manage accounts and API tokens; see package
// [github.com/nugget/shadetree/internal/account] for the rules. They never
// migrate the database: they refuse one whose schema does not match this
// binary exactly, so a newer build run against a deployed database cannot
// migrate it ahead of its server. They can run inside the container or from
// any machine that reaches the database.
//
//   - user add creates a user, an administrator with -admin, titled -name.
//   - user list prints every user.
//   - user disable disables a user and revokes the user's tokens.
//   - user revoke-all revokes every token, for use after restoring a backup.
//   - token create issues a token for a user and prints only the token on
//     standard output, its only copy; -name says what it is for and is
//     required, and -expires sets its lifetime, 90 days unless given as whole
//     days such as 30d or a duration such as 12h, from 1 hour to 366 days.
//   - token list prints the tokens of one user, or of every user, without
//     their secrets.
//   - token revoke revokes a token given its public ID, as token list shows
//     it, or the whole token, such as one that leaked.
//
// # Environment
//
// serve and both imports read:
//
//   - SHADETREE_DATABASE_URL (required): the Shadetree database's connection
//     URL. Errors and logs never include it.
//   - SHADETREE_TIMEZONE (required): the garage's IANA timezone name, such as
//     America/Chicago, in which imports read naive dates and times and pages
//     show them. "Local" is refused.
//
// user and token read only SHADETREE_DATABASE_URL.
//
// Only import lubelogger reads:
//
//   - SHADETREE_LUBELOGGER_DATABASE_URL (required): the LubeLogger source
//     database's connection URL. Errors and logs never include it.
//
// Only serve uses these, except that health uses SHADETREE_LISTEN to find the
// server it checks. health refuses the same invalid values that serve does:
//
//   - SHADETREE_LISTEN: the listen address, a loopback IP address and a port
//     from 1 to 65535; 127.0.0.1:8080 when unset or empty.
//   - SHADETREE_API_LISTEN: optional, an address that answers only the API,
//     such as :8081 for every interface; its host must be a literal IP
//     address or empty, and its port must differ from SHADETREE_LISTEN's.
//   - SHADETREE_GARAGE_NAME: the pages' title, "Shadetree" when unset or
//     blank.
//
// # Diagnostics
//
// Standard output carries only a command's result. Diagnostics are JSON
// events from [log/slog] on standard error, such as each applied migration and,
// from serve, its address and each request, except passing health checks,
// which are logged at Debug level and so not shown. A failed command logs one
// "command failed" event at level ERROR whose "error" key holds the cause,
// and exits with status 1. An interrupt or SIGTERM cancels work in progress:
// serve shuts down as described above, and an import that has not yet
// committed fails without changing the imported rows.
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
func runme(ctx context.Context, stdout, stderr io.Writer, args []string, getenv func(string) string) error {
	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	if err := runCommand(ctx, args, stdout, logger, getenv); err != nil {
		logger.ErrorContext(ctx, "command failed", "error", err)
		return err
	}
	return nil
}

// usage is the synopsis returned as the error for arguments that match no
// command, and by import roadtrip for missing or invalid arguments, so it
// reaches the operator through the "command failed" event.
const usage = "usage: shadetree version | shadetree serve | shadetree health | shadetree import lubelogger | " +
	"shadetree import roadtrip -vehicles MAPPING.json EXPORT.csv [EXPORT.csv ...] | " +
	"shadetree user add [-admin] [-name NAME] USERNAME | shadetree user list | shadetree user disable USERNAME | " +
	"shadetree user revoke-all | shadetree token create -name NAME [-expires 90d] USERNAME | " +
	"shadetree token list [USERNAME] | shadetree token revoke TOKEN_ID"

// runCommand dispatches on the exact shape of args and returns the command's
// error unlogged, leaving that to runme. When ctx is already canceled it
// runs nothing and returns a "command canceled" error wrapping ctx.Err().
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
	case slices.Equal(args, []string{"health"}):
		return health(ctx, output, getenv)
	case slices.Equal(args, []string{"import", "lubelogger"}):
		return importLubeLogger(ctx, output, logger, getenv)
	case len(args) >= 2 && args[0] == "import" && args[1] == "roadtrip":
		return importRoadTrip(ctx, args[2:], output, logger, getenv)
	case len(args) >= 1 && args[0] == "user":
		return runUser(ctx, args[1:], output, logger, getenv)
	case len(args) >= 1 && args[0] == "token":
		return runToken(ctx, args[1:], output, logger, getenv)
	default:
		return errors.New(usage)
	}
}

// version and revision are set with -ldflags "-X main.version=... -X
// main.revision=..." by builds that have no VCS metadata to stamp, such as the
// release image, whose build context leaves out .git. They are never changed
// at run time.
var version, revision string

// identity is the build identity that `version` prints. Its JSON field names
// are the command's output format; see the package documentation.
type identity struct {
	Version   string `json:"version"`
	GoVersion string `json:"go_version"`
	Revision  string `json:"revision,omitempty"`
	Modified  bool   `json:"modified"`
}

// buildIdentity reads the identity the go command stamped into the binary,
// then applies the version and revision set at link time, if any.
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

// moduleIdentity reads the identity the go command stamped into the binary.
// Version stays "dev" when the build recorded no module version or only
// "(devel)"; Revision and Modified stay zero without VCS stamping, such as
// under -buildvcs=false.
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
