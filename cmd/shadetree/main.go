// Command shadetree imports a garage's fuel history into PostgreSQL, serves
// the fleet and each vehicle's records and paperwork to signed-in browsers,
// and a token-protected JSON API, copies paperwork from paperless-ngx into its own
// file store, manages the users, their passwords, and API tokens, and
// reports its build identity.
//
// Usage:
//
//	shadetree version
//	shadetree serve
//	shadetree health
//	shadetree import lubelogger
//	shadetree import roadtrip -vehicles MAPPING.json EXPORT.csv [EXPORT.csv ...]
//	shadetree user add [-admin] [-name NAME] USERNAME
//	shadetree user reset USERNAME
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
// version writes the build identity to standard output as one JSON object,
// [buildinfo.Info]: "version", "revision", "branch", "modified",
// "build_date", "build_user", "go_version", and "platform", leaving out
// fields the build did not record. It reads no configuration.
//
// serve applies pending migrations, then serves the fleet and each
// vehicle's records, paperwork, and fuel log, with MPG, to signed-in
// browsers, and the JSON API under /api/, over HTTP on SHADETREE_LISTEN; see packages
// [github.com/nugget/shadetree/internal/web] and
// [github.com/nugget/shadetree/internal/api]. Every API request must carry a
// valid API token. Browsers keep the session cookie only from an HTTPS
// site, though most also take it from localhost or a loopback address, so
// anything else reaches the pages through an HTTPS proxy. When SHADETREE_API_LISTEN is set, serve also listens there and
// answers only the API.
// It serves until interrupted, then gives requests in progress up to 10
// seconds to finish. It exits with status 0 when they all finish in time;
// otherwise it closes their connections and fails with a "shut down" error.
//
// When SHADETREE_PAPERLESS_URL is set, serve also runs the paperless-ngx
// scanner once it listens: a pass at once, then another 15 minutes after
// each one ends. Each pass lists the paperless-ngx documents that carry any
// of the configured tags, and copies the original and the OCR text of each
// one whose file Shadetree doesn't hold yet into the file store, after
// checking the bytes against paperless-ngx's SHA-256, then records the
// document; see package
// [github.com/nugget/shadetree/internal/paperless]. A pass is refused,
// before anything is downloaded, while the token can see any document
// outside those tags. paperless-ngx is a source, not a dependency: a pass
// that fails is logged and tried again at the next one, and the API and the
// health check never wait on it. An interrupt cancels the scanner's request
// in flight, and serve waits for the scanner before it closes the
// database.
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
// vehicle mapping file, a JSON object from each Road Trip vehicle name to the
// ID of the Shadetree vehicle that gets its fuel, or "skip", such as
//
//	{"Test Roadster": 7, "Old Hatch": "skip"}
//
// The mapping must list exactly the vehicles the exports name, each once, and
// the import never creates a vehicle. The flag must come before the exports;
// any argument after the first export is read as another export's path.
// Every file is read before the database is opened, so an unreadable or
// invalid file changes nothing. Like user and token, it never migrates, and
// refuses a database whose schema does not match this binary exactly, so it
// can run against a deployed database from the server's own image.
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
//   - user add creates a user, an administrator with -admin, titled -name,
//     and prints a link that sets the user's password, as user reset does.
//   - user reset prints a link that sets a user's password once, within 24
//     hours, and replaces any earlier link still unused. Using it ends the
//     user's sessions. The link starts with SHADETREE_PUBLIC_URL, or is a
//     path to put after Shadetree's address when that is unset.
//   - user list prints every user.
//   - user disable disables a user and ends the user's tokens, sessions,
//     and password links.
//   - user revoke-all ends every token, session, and password link, for use
//     after restoring a backup.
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
// user and token read only SHADETREE_DATABASE_URL, and user add and user
// reset also read:
//
//   - SHADETREE_PUBLIC_URL: optional, the address at which people reach
//     Shadetree, such as https://shadetree.example.com, an http or https URL
//     with a host and no path, query, or fragment.
//
// Only import lubelogger reads:
//
//   - SHADETREE_LUBELOGGER_DATABASE_URL (required): the LubeLogger source
//     database's connection URL. Errors and logs never include it.
//
// Only serve uses these, except that health uses SHADETREE_LISTEN to find the
// server it checks. health refuses the same invalid values that serve does:
//
//   - SHADETREE_LISTEN: the listen address, a literal IP address, or none
//     for every interface, and a port from 1 to 65535; 127.0.0.1:8080 when
//     unset or empty. health checks it over loopback when it names every
//     interface.
//   - SHADETREE_API_LISTEN: optional, an address that answers only the API,
//     such as :8081 for every interface; its host must be a literal IP
//     address or empty, and its port must differ from SHADETREE_LISTEN's.
//   - SHADETREE_DATA_DIR: optional, the directory of the file store; see
//     package [github.com/nugget/shadetree/internal/files]. While it is
//     unset serve opens no store, the API's routes that store, send, or
//     attach a file answer no_file_store, and the scanner can't be turned
//     on. It
//     must be an absolute path with no trailing slash, repeated slash, or .
//     or .. element, and not /. When it is set, serve opens the store before
//     it touches the database, creating sha256/ and tmp/ there, removes
//     temporary files that interrupted writes left more than a day before,
//     and logs "file store checked". If any of that fails, serve stops
//     before it migrates, with an error that names the variable and never
//     the directory.
//   - SHADETREE_PAPERLESS_URL: optional, paperless-ngx's address, which
//     turns the scanner on. It must use https, name a host, and have no
//     user info, query, or fragment; a path is the prefix paperless-ngx is
//     served under. TLS verifies the certificate against its host name.
//     It needs SHADETREE_DATA_DIR and the three variables below, which
//     must not be set without it.
//   - SHADETREE_PAPERLESS_ADDRESS: the IP address and port that every
//     connection to paperless-ngx dials, such as 192.0.2.10:443, so nothing
//     depends on looking the URL's host up. It must not be unspecified.
//   - SHADETREE_PAPERLESS_TOKEN: the API token of a paperless-ngx user that
//     can see the tagged documents alone, 40 lowercase hex digits. Errors
//     and logs never include it.
//   - SHADETREE_PAPERLESS_TAGS: the IDs of the tags whose documents the
//     scanner copies: 1 to 20 distinct positive IDs separated by commas,
//     without spaces, such as 4,17.
//
// # Diagnostics
//
// Standard output carries only a command's result. Diagnostics are JSON
// events from [log/slog] on standard error, such as each applied migration
// and, from serve, a "starting" event whose "build" attribute is the build
// identity that `version` prints, its address, and each request, except
// passing health checks, which are logged at Debug level and so not shown. A
// failed command logs one "command failed" event at level ERROR whose
// "error" key holds the cause, and exits with status 1. An interrupt or
// SIGTERM cancels work in progress: serve shuts down as described above, and
// an import that has not yet committed fails without changing the imported
// rows.
//
// serve logs "paperless scanner off" once when the scanner has no URL, and
// otherwise "paperless scanner on", then a "paperless scan" event for each
// pass, with its counts. A pass that can't run logs "paperless scan
// refused", when the listing fails its checks, or "paperless scan failed".
// Each document taken in, restored, skipped, or failed, and each stored
// file missing, has an event of its own. They carry IDs, counts, sizes,
// digests, and statuses: never the token, nor a document's title, text,
// correspondent, notes, or file name.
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

	// Embedded zone data lets SHADETREE_TIMEZONE resolve in minimal images.
	_ "time/tzdata"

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
		if err := json.NewEncoder(output).Encode(buildinfo.Read()); err != nil {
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
		return importRoadTrip(ctx, args[2:], output, getenv)
	case len(args) >= 1 && args[0] == "user":
		return runUser(ctx, args[1:], output, logger, getenv)
	case len(args) >= 1 && args[0] == "token":
		return runToken(ctx, args[1:], output, logger, getenv)
	default:
		return errors.New(usage)
	}
}
