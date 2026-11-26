# Shadetree design

This page records the decisions that shape the code. The [README](../README.md)
holds the scope and roadmap, and [install.md](install.md) covers operation.
Change a fixed decision only by agreement, and update this page in the same pull
request.

## Fixed decisions

| Area | Decision |
| --- | --- |
| Tenancy | One garage per installation. The garage name, IANA timezone, and optional logo are configuration; there is no settings table. |
| People | Local accounts created by an admin from the command line. An admin flag gates administrative actions; any signed-in user can enter and edit records. Accounts are disabled, never deleted. |
| Sign-in | Argon2id password hashes and server-side sessions. No OIDC or single sign-on. Second factors are parked. |
| Service | One Go binary. Subcommands under `runme`: `serve`, `import`, `user`, and `version`. `serve` and `import` share configuration and apply pending migrations before writing to Shadetree's database. |
| Web | Standard-library `net/http` and server-rendered `html/template` pages using plain forms and POST-redirect-GET. A vendored HTMX file is added only when an interaction needs it. A JSON API waits until after v0.1. |
| Database | PostgreSQL through `pgx/v5` and `pgxpool`, with one application role. Integration tests run against PostgreSQL 17. |
| Migrations | Numbered SQL files embedded in the binary and applied by a small in-house runner that holds an advisory lock, runs each file in a transaction, and refuses a database newer than the binary. |
| Files | Attachments are stored on a data volume under SHA-256 names and accessed through `os.Root`. |
| Deployment | An amd64 OCI image run as a Portainer stack with its own PostgreSQL. Traefik routes to it over a Docker network: until accounts arrive in M3 only through an entrypoint on the host's tailnet interface, and from M3 also through a public one. The repository ships only an example stack; site-specific settings live in a private deployment repository. |

## Data model

Tables arrive with the milestone that uses them:

- **M1:** `vehicles` and `fuel_logs`.
- **M3:** `users`, `sessions`, and `import_cutovers`. Records gain nullable
  `created_by` and `updated_by`. `created_by` stays null on imported rows;
  `updated_by` records whoever edits a row, including an imported row after its
  cutover.
- **M4:** `work_records` (kind: service, repair, upgrade, inspection, or expense),
  `work_record_parts`, and `attachments`.

Conventions:

- Money is integer cents in columns ending in `_cents`, never floating point.
  Fuel volume and unit price are `numeric(9,4)` and `numeric(7,4)`; Road Trip
  records some fill volumes to four decimal places.
- Each vehicle records its distance and volume units. Odometer readings are
  integers. Importers round a fractional reading to the nearest whole unit, and
  money to the nearest cent, half up.
- Fuel fills are `timestamptz`. A source's naive local times, and dates without a
  time (read as midnight), are interpreted in the garage timezone. LubeLogger
  stores fuel dates as midnight, so the importer refuses any other time of day
  rather than guess at it. Work records use `date`, so a calendar day never
  shifts.
- VIN, plate, and model year are optional, since historic vehicles may lack a
  modern VIN. A registration is not a vehicle identity.
- Enumerations are `text` with `CHECK` constraints. Records carry `created_at`
  and `updated_at`, and a user's delete sets `deleted_at`.
- MPG is computed, never stored, and only at full fills, taking a vehicle's fills
  in odometer order. MPG is (this odometer − baseline odometer) ÷ (the volume of
  every fill after the baseline, up to and including this one). The baseline is
  the most recent earlier full fill, so partial fills accumulate and the
  baseline's own volume is excluded. A vehicle's first fill, and any fill marked
  as following a missed fill (Road Trip's reset flag, LubeLogger's missed
  fuel-up), has no MPG and drops all earlier fuel from the calculation; if it is
  a full fill, it becomes the next baseline. This matches Road Trip's own MPG
  column. The result is in the vehicle's own units, distance per volume: miles
  per US gallon for vehicles recorded in miles and gallons, kilometers per liter
  for metric ones. Values are never converted between unit systems.
- Notes are plain text, rendered escaped with line breaks preserved. There is no
  Markdown renderer.
- Columns are added when a feature needs them, not held in catch-all JSON.

## Imports

Shadetree replaces LubeLogger and Road Trip MPG, so it imports their history. An
import source is one tool's records of one type: Road Trip fuel, Road Trip
maintenance, Road Trip-only vehicles, LubeLogger vehicles, LubeLogger fuel, or
LubeLogger work.

- **Fuel comes from Road Trip CSV exports**, which keep time of day, fuel grade,
  unit price, and partial fills. LubeLogger fuel rows whose notes end with the Road
  Trip sync tool's generated text, `<gallons> gallons @ $<price> from
  <station>`, are copies and are skipped; the importer counts them per vehicle.
  Every other LubeLogger fuel row was entered directly and is imported. Its tags
  and attachments are not.
- **LubeLogger values are read as miles and US gallons**, the units it was used
  with. The importer refuses electric and hour-metered vehicles. A vehicle's
  name is its year, make, and model, and its VIN comes from a `VIN` extra
  field.
- **Vehicles, work records, costs, and attachments come from LubeLogger.** The
  importer reads them over SQL from a database restored from a fresh `pg_dump`,
  never from production. It opens the source read-only and refuses to run if the
  source and target are the same database. Attachment files come from a
  read-only copy of LubeLogger's data directory taken together with the dump,
  and the import fails if any referenced file is missing.
- **Each run replaces its source.** It hard-deletes the rows it imported before
  and reloads them in one transaction, so a re-run is safe. Rows without an
  `import_source` are never touched. Each imported row records its origin, for
  example `lubelogger:servicerecords:42`.
- **Vehicles are upserted, never deleted**, keyed by `import_source`, so vehicle
  IDs and entry URLs survive re-runs.
- **There is one writer per record type.** Before a source's cutover, its
  imported rows are read-only in Shadetree and new entries go into the old tool.
  A cutover follows the source's final import, is recorded in `import_cutovers`,
  and is permanent: the rows become editable and that importer refuses to run
  again. Fuel cuts over in M3 for both Road Trip and LubeLogger; vehicles and
  work cut over in M4.
- **Importers never merge rows.** Rows that look alike within a source, and Road
  Trip maintenance that resembles LubeLogger work, are imported as they are and
  listed per vehicle as likely duplicates. The operator fixes them in the source
  tool before its final import.
- A vehicle mapping file, kept outside the repository and reviewed by the
  operator, maps each Road Trip vehicle to a LubeLogger vehicle or marks it as
  Road Trip only. It is a JSON object keyed by Road Trip vehicle name, matched
  after trimming surrounding space, whose values are LubeLogger vehicle IDs or
  `"roadtrip-only"`; no key may appear twice and no two vehicles may map to one
  LubeLogger ID. The importer refuses an empty mapping, unmapped vehicles, and a
  mapped vehicle without an export, so each run replaces all Road Trip fuel. A
  Road Trip-only vehicle is created with its Road Trip name and, like a mapped
  LubeLogger vehicle, must record miles and US gallons; the LubeLogger import
  must run before a Road Trip import that maps to its vehicles.
- Importers print per-vehicle counts, volume, and cost totals so each run can be
  reconciled against its source. The Road Trip importer also compares computed
  MPG with Road Trip's on each full fill whose calculation uses only that
  export's fills with whole-mile readings, and lists any that differ. Real
  exports stay outside the repository.

## Accounts and security

Until accounts exist in M3, a deployment is reachable only on a tailnet.
`serve` listens on a loopback address unless a public URL is configured for a
proxy in another container, and it answers only requests addressed to
localhost, a loopback address, or the public URL's host, so a site that
rebinds its name to a reachable address cannot read the pages. From M3 a deployment may be reachable from the internet,
so this minimum applies before anyone but the developer uses it:

- **Passwords:** Argon2id from `golang.org/x/crypto` with fixed, versioned
  parameters and bounded concurrent hashing. Unknown usernames cost the same
  time as wrong passwords.
- **Accounts:** `shadetree user add` (optionally as admin) and `shadetree user
  reset` print a single-use set-password link, built from the configured public
  URL and valid for 24 hours. `shadetree user disable` disables an account, and
  `shadetree user revoke-all` ends every session and unused link, for use after
  a database restore. Link tokens are stored only as hashes. Opening a link only shows the form;
  submitting it consumes the token and ends the account's other sessions. There
  are no default credentials, no signup, and no self-service reset.
- **Sessions:** 256-bit random tokens, stored only as hashes. Cookies are
  `Secure`, `HttpOnly`, and `SameSite=Lax`, and a new token is issued at sign-in.
  Expiry is long and sliding so phones stay signed in. Sign-out and per-session
  revocation are supported, and disabling an account revokes all its sessions.
- **CSRF:** `net/http.CrossOriginProtection` wraps every route. GET and HEAD never
  change state, and sign-out is a POST.
- **Throttling:** sign-in attempts are limited per account and per client
  address. Forwarded client addresses are trusted only from configured proxy
  networks.
- **Routes deny by default.** A test checks that every non-public route rejects
  anonymous requests and that admin routes reject non-admins.
- **HTTP:** server and handler timeouts, request body limits, strict form
  validation, and security headers (CSP, `frame-ancestors 'none'`, `nosniff`,
  `Referrer-Policy`, and HSTS).
- **Uploads:** PDF, JPEG, and PNG only, identified with `http.DetectContentType`,
  with a size cap. File inputs accept only those types, so iOS uploads HEIC
  photos as JPEG. Files are served with their recorded type and `nosniff`;
  imported files of any other type are served only as downloads.
- **Logging:** structured `slog` events that never include passwords, tokens,
  connection strings, VINs, plates, locations, or request bodies.
- **Container:** runs as non-root with a read-only root filesystem, a tmpfs at
  `/tmp`, and no published ports. Only the data volume and `/tmp` are writable.

## Web UI

- Phone first: entry forms work one-handed at a fuel pump or in the shop. Inputs
  use at least a 16px font, and tap targets are at least 44px.
- Pages are server-rendered with plain forms. JavaScript is limited to small
  helpers, such as keeping an unsent fuel entry in the browser when a submit
  fails.
- Per-vehicle entry URLs work as bookmarks and as iOS Shortcuts.
- The theme starts from the FleetAware
  [`tokens.css`](https://github.com/wheelsdown/wdw-fleet/blob/main/docs/design/tokens.css)
  of the earlier wdw-fleet prototype, copied in with the first page and keeping
  its MIT notice. Light and dark palettes follow `prefers-color-scheme`, fonts
  use the system stack, text meets 4.5:1 contrast, and status never relies on
  color alone.

## Development and CI

`just ci` is the full gate. Developers and GitHub Actions run it identically.

- `go.mod` pins the Go toolchain. golangci-lint and govulncheck live in their
  own modules under `tools/`, apart from the application.
- The gate checks formatting, module tidiness and integrity, lint, race-enabled
  tests with coverage, reachable vulnerabilities, and pure-Go Linux amd64 and
  arm64 builds. The release image is amd64 only for now; the arm64 build keeps
  the code portable.
- Go linting requires package and exported-symbol documentation, checks GoDoc
  structure, and requires specific, explained lint suppressions. Error-handling
  checks also apply to tests. Review checks the accuracy of documented contracts;
  runnable examples exercise primary usage patterns.
- From M1, `just ci` starts PostgreSQL 17 with `just db-up`, locally and on the
  GitHub runner alike. Integration tests fail rather than skip when the database
  is unreachable.
- From M2, a version tag builds the amd64 image and publishes it to GitHub
  Container Registry. Multi-architecture and attested images are parked.
