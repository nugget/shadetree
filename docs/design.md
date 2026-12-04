# Shadetree design

This page records the decisions that shape the code. The [README](../README.md)
holds the scope and roadmap, and [install.md](install.md) covers operation.
Change a fixed decision only by agreement, and update this page in the same pull
request.

## Fixed decisions

| Area | Decision |
| --- | --- |
| Tenancy | One garage per installation. Its name and optional logo are settings that an administrator changes in the browser, kept in the database's one `settings` row; its IANA timezone is configuration. |
| People | Local accounts created by an admin from the command line. An admin flag gates administrative actions; any signed-in user or valid API token can enter and edit records. Accounts are disabled, never deleted. |
| Sign-in | API clients send a bearer token minted from the command line. Browsers sign in with a password, which only a single-use link from the command line can set, stored as an Argon2id hash, and hold a server-side session. No OIDC or single sign-on. Second factors are parked. |
| Service | One Go binary. Subcommands under `runme`: `serve`, `health`, `import`, `user`, `token`, and `version`. `serve` and `import` share configuration and apply pending migrations before writing to Shadetree's database. |
| Web | Standard-library `net/http`. The schema drives a JSON API, and the API drives the web UI, which is built after it. Pages are server-rendered `html/template` using plain forms and POST-redirect-GET. A vendored HTMX file is added only when an interaction needs it. |
| Database | PostgreSQL through `pgx/v5` and `pgxpool`, with one application role. Integration tests run against PostgreSQL 19. |
| Migrations | Numbered SQL files embedded in the binary and applied by a small in-house runner that holds an advisory lock, runs each file in a transaction, and refuses a database newer than the binary. |
| Files | Attachments and intake's documents are stored on a data volume under SHA-256 names and accessed through `os.Root`. A file is synced and renamed into place before any row names it, and never changes. Backups cover them as well as the database. |
| Intake | A vision model drafts records from scanned paperwork, and a person accepts, edits, or dismisses every draft. Shadetree keeps its own copy of each document: paperless-ngx is a source, never a runtime dependency. Models are reached through an OpenAI-compatible chat completions API or Anthropic's Messages API. |
| Deployment | `deploy/compose.yaml` is an example production stack: the amd64 image, which tracks the `:release` tag that the release workflow moves to each new release, its own PostgreSQL, and a backup service, which share an internal network. Shadetree keeps its file store on a data volume of its own, which the backup service mounts read-only. With the paperless-ngx scanner on, Shadetree also connects out to paperless-ngx over HTTPS, dialing a literal IP address and port so that it depends on no name lookup, and checking the certificate against the configured host name. It deploys as a Portainer git stack, from this repository's `main` branch or from an operator's own copy. Traefik routes its host name to it over Traefik's own Docker network: the pages, which need a signed-in browser, and the token-protected API. Every site-specific value, from the image reference to passwords, hostnames, and the backup directory, is a Portainer stack environment variable and never committed. |
| Backups | The backup service runs PostgreSQL's own image, not the Shadetree binary. Each night it writes a `pg_dump -Fc` to a host directory for another machine to pull, and keeps it only after restoring it into a scratch database whose every table has the live row count. It refuses a database with no rows and prunes only after a verified backup. Then it copies each stored file that the directory lacks, keeping a copy only once it hashes to its name, and checks that every file the kept dump names is there and whole. A missing or damaged file turns the service unhealthy but never costs the dump. File copies are never pruned. |

## Data model

A prototype schema,
[`0001_initial.sql`](../internal/database/migrations/0001_initial.sql), maps
the whole MVP object model ahead of the code that uses it, so the API and the
web UI have a shape to grow into. It is meant to change as they arrive,
through the numbered migrations beside it, such as
[`0004_documents.sql`](../internal/database/migrations/0004_documents.sql)
for intake's documents. The SQL comments describe each table and column.

- **People:** `users` and their `auth_tokens`.
- **Vehicles and fuel:** `vehicles` and `fuel_logs`. A vehicle also records
  when it entered service and when, and at what odometer reading, it was
  acquired; `details` holds facts such as oil capacity or tire sizes.
- **Registrations:** a `registrations` row is one registration period: the
  jurisdiction as an ISO 3166-2 code such as `US-TX`, or an ISO 3166-1 alpha-2
  code such as `DE` where registration is national, the plate and class, the
  days the period starts and expires, when it was issued, if anything records
  that, and what it cost. A renewal paid ahead is issued months before its
  period starts. Renewing adds a row, so earlier rows are the history.
  Anything jurisdiction-specific, such as the county or a sticker number, goes
  in `details`. A vehicle that is never registered, such as a mower, has
  none.
- **Maintenance plans:** a `job_types` row is a kind of job, such as an oil
  change, with default parts and tools. A `vehicle_jobs` row pairs a job type
  with a vehicle and holds its schedule, its own parts and tools, and notes.
  `worklists` group job types, such as a 30k service, for one vehicle or the
  whole garage.
- **Work:** a `work_records` row is a visit to the shop or the driveway, or
  a purchase such as a parts order. It holds one invoice, so a visit billed
  on two, such as a no-charge maintenance-plan invoice and a customer-pay one,
  is two records. It starts as `planned` when someone is about to do a job,
  and becomes `done`. It keeps the shop's invoice number, which finds a second
  scan of the same invoice, and `details` holds what else the paperwork says,
  such as the shop's jobs with their own totals. Its `work_record_lines` are
  the parts, labor, fees, taxes, and discounts it used or charged, each
  labeled with the shop's job where the invoice letters them, and its
  `work_record_jobs` are the vehicle jobs it covers, each done or skipped,
  with any measurements taken. Work known only secondhand, such as a
  previous owner's receipts, is a work record of kind `baseline`; imported
  history keeps its own kind.
- **Files and history:** a `documents` row is a file taken in for review,
  such as a scan copied from paperless-ngx, with the paperless-ngx document
  it came from. It belongs to no record yet, so it is not an attachment; when
  review accepts its records, their attachments will name the same stored
  file. Intake adds one document for each file and never changes or deletes
  one. The source's text for a file, such as its OCR, is a stored file of its
  own, so change events never copy it. An `attachments` row puts a stored
  file on a vehicle, work record, or registration, which it names by table
  and ID, with a title, notes, and, for a file copied from paperless-ngx,
  that document's ID. A file is uploaded once and can be attached to several records, as
  a scan that holds two invoices is to both work records. A `readings` row
  is what a reader made of a stored file: its text, such as paperless-ngx's
  OCR, or a model's draft of the records a scan holds, with the reader's
  name and its prompt. It belongs to the file, since it depends only on the
  file's bytes and on what read them, and readings are only added, so a
  better model's reading sits beside the old ones to be compared. `events`
  record who changed what, when, and why, with the values before and after;
  nothing updates or deletes them.
- **Settings:** one `settings` row holds what makes an installation its
  own: the site's name and its logo, a stored file. Each setting is a
  column of its own type, so adding one is a migration, and there is no
  row until an administrator first saves them; until then, each setting
  has its default.
- **Stored files:** a `bytea` column whose name ends in `_sha256` names a
  file in the file store by its SHA-256, so the files a database names can
  be listed from its schema alone, as the nightly backup lists them. A
  column holding any other kind of hash takes another name, such as
  `auth_tokens.secret_hash`.

Schedules, odometer readings, and due jobs:

- A schedule rule is JSON, such as `{"every_distance": 5000, "every_months":
  6}`; whichever limit comes first makes the job due. A rule may also give a
  first interval, a wear limit, or a lead time before the registration expires.
  `factory_rule` holds what the manual says and `rule` the owner's override,
  with `rule_note` saying why, so an override never loses the factory value.
  An override, or switching a job off, also writes an event.
- The current odometer reading is the highest among a vehicle's fills and done
  work records; there is no separate odometer log.
- A job's next due point is computed in Go from the effective rule (the
  override, or else the factory rule) and the job's latest `work_record_jobs`
  row, by date and then odometer, whose outcome is `done` on a work record that
  is `done` and not deleted. A skipped job stays due, and jobs on planned or
  in-progress records don't count. Due points are never stored, so completing
  a planned work record is what resets a schedule.
- A vehicle's current registration is the one whose period starts last,
  among those not deleted; the later row breaks a tie. A renewal paid ahead
  is current from the day it is recorded, so its reminder stops then. Its
  renewal is due at `expires_on`, which the jurisdiction sets, so the date is
  stored rather than computed, and reminders count back from it. A current
  registration with no expiry, such as a vehicle filed as kept off the road,
  has nothing to renew.
- An inspection that must pass before renewal, such as an emissions test in a
  Texas emissions county, is a vehicle job with a rule such as
  `{"before_registration_days": 90}`. It comes due that many days before the
  current registration expires. A test counts toward that renewal if it was
  done no earlier than that, so one done after the registration lapsed still
  counts for a late renewal, as Texas allows.

Conventions:

- The schema stays simple while it settles: foreign keys to parent rows,
  `NOT NULL` on the columns every row needs, and `UNIQUE` where imports,
  tokens, pairings, and documents need it. Shapes still in flux, such as
  schedule rules, parts and tools lists, measurements, and vehicle details,
  are JSONB; a field moves into its own column once its shape settles or a
  query needs it. There are no `CHECK` constraints or triggers: Go validates
  values, and every writer that updates a row sets `updated_at`.
- Money is integer cents in columns ending in `_cents`, never floating point.
  Fuel volume and unit price are `numeric(9,4)` and `numeric(7,4)`; Road Trip
  records some fill volumes to four decimal places. A work record line's
  quantity is `numeric(10,3)`, for amounts such as 5.5 quarts.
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
- Enumerations are `text`, held in Go as named string types and validated
  there. Records carry `created_at` and
  `updated_at`, and a user's delete sets `deleted_at`. Records also carry
  nullable `created_by` and `updated_by`: `created_by` stays null on imported
  rows, and `updated_by` records whoever edits a row, including an imported
  row after its cutover.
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

### Records in Go

Each kind of record has its own package, such as `internal/vehicle`, holding
its type, the fields a person writes, and the rules that need no database.
That package is the record's one definition, because a field described in
several places drifts:

- The store imports it to read and write the record, and it never imports
  the store.
- The API sends and receives it as it is, so its JSON tags are the wire
  format, and a change event holds the same JSON as the API.
- Every value has its true type in Go and in the schema. A date is a
  `civil.Date` in a `date` column, never a string. An exact decimal is a
  scaled integer type that carries its scale through its own SQL and JSON
  methods. In JSON it is a number, never a string, and a value with more
  decimal places than its column keeps is refused rather than rounded.
  Money is integer cents. A file's SHA-256 is a `files.Digest`: 32 bytes in
  a `bytea` column, and 64 lowercase hex digits in JSON.
- Nullability matches across layers: a column that allows NULL is a pointer
  in Go and `null` in JSON, and a NOT NULL column is a plain value. NOT NULL
  text uses `""` when unrecorded, and `details` uses `{}`.
- Instants are UTC, and dates are `YYYY-MM-DD`.

## Imports

Shadetree replaces LubeLogger and Road Trip MPG, so it imports their fuel.
Vehicles are entered in Shadetree, through the API, before their records
arrive. Their maintenance entries are not imported: work history comes from
paperwork instead, through [document intake](#document-intake), and the entries
become its checklist. An import source is one tool's records of one type: Road
Trip fuel, LubeLogger vehicles, or LubeLogger fuel.
Document intake is not an import: its rows are added, never replaced or
deleted, and carry `paperless_id`, not `import_source`.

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
- **Road Trip fuel goes to vehicles entered in Shadetree.** Its vehicle
  mapping names them, and that importer never creates or changes a vehicle.
- **The LubeLogger importer still creates its own vehicles**, from before
  vehicles could be entered. It can't yet attach fuel to a vehicle entered in
  Shadetree, so running it against a database whose vehicles were entered
  there adds a second copy of each vehicle.
- **LubeLogger is read over SQL**, with its vehicles and directly entered fuel,
  from a database restored from a fresh `pg_dump`, never from production. The
  importer opens the source read-only and refuses to run if the source and
  target are the same database.
- **Each run replaces its source.** It hard-deletes the rows it imported before
  and reloads them in one transaction, so a re-run is safe. Rows without an
  `import_source` are never touched. Each imported row records its origin, for
  example `lubelogger:servicerecords:42`.
- **LubeLogger's vehicles are upserted, never deleted**, keyed by
  `import_source`, so vehicle IDs and entry URLs survive re-runs.
- **There is one writer per record type.** Before a source's cutover, its
  imported rows are read-only in Shadetree and new entries go into the old tool.
  A cutover follows the source's final import, is recorded in Shadetree, and is
  permanent: the rows become editable and that importer refuses to run again.
  The table that records cutovers arrives with the first one. Road Trip fuel
  keeps arriving through its importer until phone entry in Shadetree can
  replace it. Fuel then cuts over, for both Road Trip and LubeLogger, and so do
  the vehicles LubeLogger created.
- **Importers never merge rows.** Rows that look alike within a source are
  imported as they are and listed per vehicle as likely duplicates. The
  operator fixes them in the source tool before its final import.
- A vehicle mapping file, kept outside the repository and reviewed by the
  operator, gives each Road Trip vehicle's fuel to a Shadetree vehicle or
  skips it. It is a JSON object keyed by Road Trip vehicle name, matched after
  trimming surrounding space, whose values are Shadetree vehicle IDs or
  `"skip"`; no key may appear twice and no two Road Trip vehicles may map to
  one Shadetree vehicle. The importer refuses an empty mapping, unmapped
  vehicles, and a mapped vehicle without an export, naming every one, so each
  run replaces all Road Trip fuel. A mapped vehicle must exist, not be
  deleted, and record miles and US gallons.
- **The Road Trip importer runs against production.** It never migrates, and
  refuses a database whose schema doesn't match its binary, so a newer build
  can't migrate production ahead of its server.
- Importers print per-vehicle counts, volume, and cost totals so each run can be
  reconciled against its source. The Road Trip importer also compares computed
  MPG with Road Trip's on each full fill whose calculation uses only that
  export's fills with whole-mile readings, and lists any that differ. Real
  exports stay outside the repository.

## Document intake

From M4, work history comes from paperwork: shop invoices, parts receipts, and
registration papers, most of them already scanned into paperless-ngx. A vision
model drafts records from each document, and a person checks every draft
before it becomes a record.

- **Shadetree keeps its own copy.** Each document is stored in the file store
  under its SHA-256, with where it came from, such as a paperless-ngx document
  ID. No record depends on the source still holding the document, and the
  same file is never taken in twice.
- **paperless-ngx is a source, not a dependency.** A scanner inside `serve`
  lists every relevant document each pass, every 15 minutes, and copies the
  original and the OCR text of each file it doesn't hold. A pass that fails
  is logged and the next one tries again, and the API never waits on
  paperless-ngx. Shadetree reads each document itself, because the tags,
  correspondent, and date that paperless-ngx holds for it can be missing or
  wrong.
- **Relevance is a few tags.** Which tags is a site setting. A document the
  tags miss gets in when someone tags it in paperless-ngx, which fixes
  paperless-ngx too; there is no other way in, so the tags stay the only
  boundary.
- **The token sees what Shadetree copies, and no more.** It lives on the
  public-facing host, so its paperless-ngx user may view the tagged
  documents alone. The scanner checks that on every pass, by counting what
  the token sees, and refuses to download anything while that is more than
  the tagged documents.
- **A full listing each pass, and no cursor.** The scanner compares each
  listed document's SHA-256 with the files Shadetree holds, so it finds new
  documents, newly tagged ones, and new versions alike, and also catches
  what a modified-since cursor misses: documents restored from the trash or
  reprocessed, and changes whose timestamps land out of order. A file that
  Shadetree lost is copied again from the source. A pass with nothing new
  sends two small requests.
- **One file, one document.** A new version of a document is a new
  document, and the first stays; identical bytes under two paperless-ngx IDs
  are one document, under the first ID. The OCR text is a stored file of its
  own, as paperless-ngx had it when the file was taken in, and is never
  refreshed. Documents that paperless-ngx later trashes or untags stay in
  Shadetree.
- **The model drafts; a person decides.** A draft holds the document's kind,
  such as a repair order, parts order, registration, or title; its vendor,
  date, odometer reading, vehicle, and invoice number; and its jobs, lines,
  and totals. A person accepts the draft, edits it first, or dismisses the
  document. Text in a document is data: the prompts tell the model to ignore
  instructions in it, and review is the backstop.
- **Two readings, checked in Go.** The model reads each document twice: once
  for everything, and once for the money alone. Shadetree checks that each
  job's parts, labor, and other charges add up to its total, that the totals
  add up to the amount due, that the two readings agree, and that the VIN, or
  its last eight characters, matches a vehicle. Drafts that share a vendor and
  an invoice number are flagged as duplicates, since two scans of one invoice
  have different hashes. A draft shows every check that failed.
- **Models are configurable.** One client speaks the OpenAI-compatible chat
  completions API that vLLM, LM Studio, and OpenAI serve, and another speaks
  Anthropic's Messages API. The model gets page images, plus the source's OCR
  text when there is one, and must answer in a JSON schema. With no model
  configured, intake is off. While the model server is down, documents wait
  and intake retries.
- **LubeLogger and Road Trip become a checklist.** Their maintenance entries
  are not imported. Shadetree lists each one with the work record that covers
  it, so the paperwork misses no visit.

## Accounts and security

The pages need a signed-in browser, and the API, under `/api/v1/`, needs a
token on every request; both share `serve`'s listen address, and the API may
also have one of its own that answers it alone. A deployment may be
reachable from the internet, so this minimum applies before anyone but the
developer uses it:

- **API tokens:** a token is minted from the command line for a named user,
  has an expiry, and is printed once. It pairs a public ID with a 256-bit
  random secret; only the secret's SHA-256 hash is stored, and a presented
  secret is compared with it in constant time. Clients send a token only in an
  `Authorization: Bearer` header, never in a URL. A token can be revoked, and
  records when it was last used. Any valid token has full access for now;
  scopes wait until a client needs less. Every refusal, whatever its reason,
  is the same 401, and a database outage is a 503, never a 401.
- **Accounts:** `shadetree user add` (optionally as admin) creates an account,
  and `shadetree user disable` disables one, which ends its tokens, sessions,
  and unused links. `shadetree user revoke-all` ends every token, session, and
  unused link, for use after a database restore. There are no default
  credentials and no signup. These commands, and `shadetree token create`,
  `list`, and `revoke`, write an audit event for each change and never
  migrate the database: they refuse a schema that does not match their
  build, so one run from a newer checkout cannot migrate a deployed database.
- **Routes deny by default.** Every API route needs a token, and every page
  but sign-in, sign-out, the password form, the stylesheets, the logo, and
  the health check needs a session, including routes added later. Tests
  check that non-public routes reject anonymous requests, and that admin
  routes, such as the settings page, reject non-admins.
- **HTTP:** server and handler timeouts, request body limits, strict input
  validation, and security headers (CSP, `frame-ancestors 'none'`, `nosniff`,
  `Referrer-Policy`, and HSTS). Forwarded client addresses are trusted only
  from configured proxy networks.
- **Request bodies are read strictly.** A body is one JSON object whose keys
  match the record's exactly, case included, each at most once, in valid
  UTF-8. Anything else is refused with a 400 that names the field, rather
  than guessed at, because a guess can save a value other than the one the
  client meant. The 400 never repeats a value, and names no key inside
  `details` or a reading's `result`, whose keys are data. Each may nest 64
  levels, and its numbers' exponents stay within 30 either way: PostgreSQL
  writes 1e100000 out digit by digit, and responses wrap them deeper still.
- **Uploads:** PDF, JPEG, and PNG only, identified with `http.DetectContentType`,
  with a size cap: the API and intake take files of up to 64 MiB, and intake
  takes source text of up to 16 MiB. The settings page takes a logo, a JPEG
  or PNG of up to 500 KB, in a form within the pages' 1 MiB limit. An API
  upload's body is the file itself, the one body allowed past 1 MiB, and an
  upload or a download gets five minutes to move its bytes. File inputs accept only those types, so iOS uploads
  HEIC photos as JPEG. Files are served with the type their bytes show and
  `nosniff`; a stored file of any other type, such as OCR text, is served
  as `application/octet-stream`. The pages serve them to signed-in browsers
  without the pages' Content-Security-Policy, which would stop a browser's
  PDF viewer, and frame only Shadetree's own files. The logo alone is
  served to anyone, since the sign-in page shows it, and only as a JPEG or
  PNG, under the pages' policy.
- **Logging:** structured `slog` events that never include passwords, tokens,
  connection strings, VINs, plates, locations, request bodies, or a
  document's text, title, or file name.
- **Container:** runs as non-root with a read-only root filesystem, a tmpfs at
  `/tmp`, and no published ports. Only the data volume and `/tmp` are writable.

Browser sign-in adds:

- **Passwords:** 15 to 256 characters, hashed with Argon2id from
  `golang.org/x/crypto` with RFC 9106's second recommended parameters, which
  each hash records, so they can change later. At most two hashes run at once.
  Unknown usernames cost the same time as wrong passwords.
- **Set-password links:** `shadetree user add` and `shadetree user reset` print
  a single-use set-password link, built from `SHADETREE_PUBLIC_URL` and valid
  for 24 hours; a newer link replaces an unused one. Link secrets are stored
  only as hashes, and travel in the query string, which the request log
  leaves out. Opening a link only shows the form; submitting it uses the
  link and ends the account's sessions. There is no self-service reset.
- **Sessions:** 256-bit random secrets, stored only as hashes, in a
  `__Host-` cookie that is `Secure`, `HttpOnly`, and `SameSite=Lax`, and new
  at each sign-in. A session ends 30 days after its last use, so phones stay
  signed in. Signing out ends it; setting a password, disabling the account,
  or `user revoke-all` ends them all. Ending one session from elsewhere waits
  for a page that lists them.
- **CSRF:** `net/http.CrossOriginProtection` wraps every route. GET and HEAD never
  change state, and sign-in and sign-out are POSTs.
- **Throttling:** sign-in attempts are limited per account and per client
  address. Forwarded headers are not trusted yet, so behind a proxy every
  attempt shares the proxy's address.

## Web UI

The first pages are plain and read-only, but for the settings page, where
an administrator names the site and gives it a logo. Each vehicle lists its
records and paperwork; a work record adds up its lines against its total; and each
attached file shows beside every reading of it, with the prompt each reader
was given, so a person can check a record against the paper it came from
and compare one model's reading with another's. Review pages for intake's
drafts come next. The web UI proper arrives in M5:

- Phone first: entry forms work one-handed at a fuel pump or in the shop. Inputs
  use at least a 16px font, and tap targets are at least 44px.
- Pages are server-rendered with plain forms. JavaScript is limited to small
  helpers, such as keeping an unsent fuel entry in the browser when a submit
  fails.
- Per-vehicle entry URLs work as bookmarks and as iOS Shortcuts.
- The theme starts from the FleetAware
  [`tokens.css`](https://github.com/wheelsdown/wdw-fleet/blob/main/docs/design/tokens.css)
  of the earlier wdw-fleet prototype, copied in with M5's first page and
  keeping its MIT notice. Light and dark palettes follow `prefers-color-scheme`, fonts
  use the system stack, text meets 4.5:1 contrast, and status never relies on
  color alone.

## Development and CI

`just ci` is the full gate. Developers and GitHub Actions run it identically.

- `go.mod` pins the Go toolchain. golangci-lint and govulncheck live in their
  own modules under `tools/`, apart from the application.
- The gate checks formatting, module tidiness and integrity, lint, race-enabled
  tests with coverage, reachable vulnerabilities, pure-Go Linux amd64 and
  arm64 builds, the release image build, and that the example stack is valid
  Compose and runs the PostgreSQL the tests use. The release image is amd64
  only for now; the arm64 build keeps the code portable.
- Go linting requires package and exported-symbol documentation, checks GoDoc
  structure, and requires specific, explained lint suppressions. Error-handling
  checks also apply to tests. Review checks the accuracy of documented contracts;
  runnable examples exercise primary usage patterns.
- From M1, `just ci` starts PostgreSQL 19 with `just db-up`, locally and on the
  GitHub runner alike. Integration tests fail rather than skip when the database
  is unreachable.
- Merges to `main` require the Go CI check, reported by GitHub Actions, to
  pass, along with the review and signed-commit rules of the repository's
  ruleset. A weekly workflow runs the same gate on `main` to catch newly
  published vulnerabilities between changes; GitHub pauses it after 60 days
  without repository activity, and it is kept apart from `ci.yml` so the
  required check never pauses with it.
- Releases are immutable GitHub releases with attested images:
  - The repository owner runs `just release` from their own checkout. On a
    clean `main` that matches `origin/main` and passed CI, it signs an
    annotated version tag (`v0.0.1`, then the next patch unless a version is
    given) with the owner's git signing key and pushes it. It needs no admin
    access, so `gh` may be signed in as any account that can read the
    repository. It never tags a commit twice on its own: a failed release is
    retried with `gh run rerun`.
  - The release workflow accepts only a `vMAJOR.MINOR.PATCH` tag that the
    owner pushed, that GitHub verifies as signed, and that points at a commit
    on `main`. It does not pin the signing key: `just verify-release` checks
    the tag against the deployer's own trusted keys before every deploy. It
    runs the same CI gate on that commit, builds the amd64 image, pushes it to
    GitHub Container Registry, and attests its build provenance.
  - Builds made by `just build`, `just image`, and the release workflow
    stamp their identity into the binary (`internal/buildinfo`): the
    version, the commit and branch, the build's time and `user@host`, and the
    Go version and platform. Other builds report only what the go command
    stamped, such as the module version and commit, or the version "dev".
    `shadetree version`, `serve`'s "starting" event, and `GET
    /api/v1/version` report the identity. A release image
    carries the OCI image annotations, as labels on its config and as
    annotations on its manifest: title, description, URLs, licenses,
    version, revision, creation time, and the base image that the
    Dockerfile names.
  - It then publishes the release with an `image.txt` asset naming the image
    by digest. It fails unless the tag still names the commit the run built,
    both before and after publishing, and unless the published release
    carries that asset and is immutable. A re-run after a successful publish
    only repeats these checks.
  - Last, it moves the `:release` image tag to that digest, as an exact copy
    of the attested manifest, but only when the release is the newest `v*`
    tag, so a re-run of an older release leaves `:release` alone.
    Production runs `:release`; a stack can pin a release's digest instead,
    after the checks in [install.md](install.md#upgrades).
  - A tag push runs the release workflow as it is in the tagged commit, so
    the workflow's own checks bind only tags on reviewed code. The repository
    settings below are what keep releases the owner's.
  - Multi-architecture images are parked.
- Before the first release, the owner sets these once in the repository
  settings, which need admin access:
  - release immutability, on;
  - a tag ruleset for `refs/tags/v*` that restricts creations, updates, and
    deletions and blocks force pushes, with only the repository admin role
    allowed to bypass it;
  - the owner's tag signing key, added to their GitHub account as a signing
    key, so that GitHub verifies their tags;
  - the Go CI required check on the `main` ruleset, with GitHub Actions as
    its source; and
  - after the first release, public visibility for the
    `ghcr.io/nugget/shadetree` package, if it is not already public.
