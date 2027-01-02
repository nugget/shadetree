# Working on Shadetree

These instructions apply throughout this repository. Follow the user's requested
scope and read existing code before making changes.

## Context and scope

- Read the [README](README.md) first. Its Scope, Roadmap, and Parked sections are
  the plan of record. Then read [docs/design.md](docs/design.md) for fixed
  decisions and [docs/install.md](docs/install.md) for operator requirements.
- This is a sole-developer open-source project: prototype, use, then iterate.
  Build only the current milestone. Do not build Parked items, speculative
  frameworks, or plugin systems unless the user asks. The prototype schema
  maps the MVP object model ahead of the code on purpose; add tables beyond it
  only when the user asks.
- Verify current source and checks before claiming something works. Design text
  is not evidence of implemented behavior.
- During early development, replace superseded pages and API routes directly.
  Skip compatibility redirects, aliases and response fallbacks unless requested.
- Ask before changing a fixed decision or expanding a milestone. When a smaller
  choice is ambiguous, make a reasonable one and say why.

## UI principles

- **Reward curiosity.** Make interesting facts easy to discover. Let people
  follow a summary to individual records, related history and original evidence.
- **Present facts and preserve context.** Distinguish when something happened
  from when someone recorded it. Make uncertainty and projections clear.
  Let each workshop decide what deserves attention.
- **Keep the focus on the vehicles and the work.** Organize activity around
  vehicles and jobs. Preserve authorship and credit people for their work.
  Do not use activity feeds to monitor people or rate their productivity.

## Go and dependencies

- Prefer the standard library: `net/http` with `ServeMux`, `html/template`,
  `log/slog`, `embed`, and focused packages. Keep domain logic testable.
- Keep `main` limited to binding process inputs and exiting. Delegate the command
  lifecycle to `runme(ctx, stdout, stderr, args, getenv)`, which returns errors
  and routes all terminal output through injected writers. Tests drive `runme`
  without replacing process globals or exiting the test process. Inject
  environment, filesystem, clock, database, and network dependencies explicitly
  as their consumers arrive.
- Pre-approved dependencies include `github.com/jackc/pgx/v5`, `golang.org/x/crypto`
  for Argon2id and `github.com/go-webauthn/webauthn` for passkeys.
  Keep verifier calls in `internal/passkey`. Review API changes on each
  upgrade. Discuss any other third-party dependency, its benefit, and its
  maintenance cost first. Do not implement cryptographic primitives yourself.
- Keep interfaces small and define them where they are consumed. Avoid catch-all
  utility packages and global state.
- Handle errors explicitly and wrap them with useful context using `%w`. Handle
  cleanup errors deliberately; never silently discard failures.
- Pass `context.Context` through request and storage operations. Close response
  bodies and rows, and check iteration errors.
- Preserve the caller's cancellation and deadlines. Do not replace an available
  context with `context.Background()`; detached cleanup needs a deliberate,
  bounded lifetime. Keep HTTP handlers thin and bound their database work as
  well as socket reads and writes.
- Use structured `slog` events with stable snake_case keys. Use INFO for
  lifecycle events, DEBUG for troubleshooting, WARN for degraded service
  and ERROR for failures. Use `s.requestLogger(ctx)` at the event site and
  `requestlog.WithTimeout` for timed request work. Keep normal requests
  quiet at INFO. Do not leave print debugging in committed code.
  Document exported identifiers and package purpose.

## Documentation

- Treat GoDoc as an interface: a reader should be able to use a package correctly
  without reading its implementation. Document exported symbols with complete
  sentences starting with their names, and each library package with
  `Package name ...`.
- Describe contracts, not signatures: units, ordering, valid inputs, zero and nil
  behavior, ownership and cleanup, errors, and concurrency guarantees where they
  matter. Distinguish implemented behavior from future requirements.
- Comment why, not how. Say what a thing is for and why it works the way it
  does; don't list fields, JSON keys, or steps that the types and code already
  show. Link the type that holds the details, such as `[vehicle.Vehicle]`,
  instead of restating them.
- Use `[Identifier]` links for related Go symbols and GoDoc headings for longer
  package documentation. Add runnable `Example*` tests for primary usage patterns
  where they help explain the contract; keep data synthetic and output stable.
- Comment unexported code when its rationale is not evident. Explain why a
  constraint, retained field, or unusual implementation is necessary; do not
  restate obvious code or add comments solely to fill space.
- Update affected GoDoc, README, operator documentation, and agent guidance in
  the same PR as the behavior they describe. Linters check documentation's
  presence and structure; review must still check its accuracy and usefulness.

## Writing style

These rules apply to everything written for this repository: docs, GoDoc,
commit messages, pull requests, issues, and release notes.

- Write forthright, straightforward prose in the inverted-pyramid style. Lead
  with what matters most to the reader: what changed, what they can now do, or
  what they must do. The first sentence or two must stand on their own; the
  rest follows in decreasing importance.
- Say plainly what works, what does not yet, and what something costs or
  risks. No hype or marketing words, no hedging, and no filler.
- Prefer short sentences, plain words, the active voice, and concrete
  specifics: commands, paths, routes, versions, and numbers.
- Write the README for a garage or shop deciding whether to self-host.
  Distinguish browser workflows from API-only writes. Keep setup details in
  `docs/install.md` and maintainer steps in the [release checklist](docs/release-checklist.md).
- Write release notes as a short progress report from the developers to
  people considering Shadetree for their workshop. Lead with what they can
  do now. Use a concrete example to show why it matters and what we learned
  building it. Be candid about what still gets in the way and how that
  guides the next work. Avoid promises about future releases.
- Update `docs/releases/vX.Y.Z.md` for the upcoming version. Keep new
  work out of notes for published releases. Mention
  technical work through its effect on the workshop. Keep setup and upgrade
  instructions in `docs/install.md`. The generated change list comes last.
  Start with `# Shadetree vX.Y.Z`, a blank line and the authored body.
  Use `just release-notes vX.Y.Z` to read the committed copy.

## Data and security

- PostgreSQL is the only database. Keep parameterized SQL in storage and
  migration code, and use transactions for changes that span rows. Do not add
  an ORM or SQLite compatibility.
- The rewrite starts with a fresh database. Keep the legacy application in
  Git history. Never run the rewrite against a legacy database.
- Use PostgreSQL for identity, relationships, uniqueness, attribution and
  atomic changes. Keep workflow and entry validation in Go. Exercise both
  with real database tests and synthetic fixtures.
- Give dates, UUIDs and exact numeric values their proper types in Go, JSON
  and PostgreSQL. Preserve original units, decimal scale and explicit false
  and zero values. Keep unknown values distinct. Check local dates and
  optional instants with `validation.ObservationTime`. Preserve the original
  input for retry receipts when filling in an omitted source offset.
  Check actual dates with `checkActualDays` and `validation.ActualDate`
  inside the write, after receipt lookup. Exempt plans and expirations
  from the limit on future dates.
- Use `requireLink` or `linkError` with a fixed field name for unavailable
  submitted references. Return 422 and reserve 404 for missing URL targets.
- Use domain types for the API. Check their writable fields against the
  database catalog and test representative JSON round trips. Keep domain
  packages independent of the store. Register records and fixed columns in
  `internal/store/bindgen`. Run `just bindings` for storage changes. Preserve
  v1 field order and encoding for retry receipts and ETags.
- Declare archive roles in `server.archiveRoutes`, browser authentication
  modes and roles in `server.webRoutes` and public identity reads in
  `server.publicRoutes`. Update
  `internal/api/openapi.json` with synthetic examples in the same PR.
  Register all handlers through `routeMux`. List new public pages and assets
  in the route tests. Run `just openapi` after changing wire types or route
  permissions. Keep the public Scalar reference self-hosted, same-origin
  and free of saved credentials.
- Keep original bytes separate from metadata. Serve downloads as binary
  attachments. Keep client-supplied names and types out of response headers.
  Preserve original bytes and attachment destinations on correction.
  Authorize before accepting an upload and again after its bounded transfer.
  Keep the socket deadlines for original uploads and downloads separate
  from the database budget. Start the database write deadline after
  receiving the body.
- Keep previews optional. Apply the original's access rules, including both
  guest opt-ins, to previews. Check visibility before using
  cached JPEGs and recheck access after rendering. Key previews by digest,
  size and page. Keep thumbnails on page one. Identify PDFs by signature.
  On a file page select the sole vehicle in whose visible history the file
  appears, otherwise select the fleet. Keep native decoders
  and temporary originals in the private renderer. Give it no archive
  credentials, persistent storage, proxy route or published port.
  Keep agent references free of credentials and submitted text.
- Never pass a record or a map containing one as a SQL argument. Driver
  errors can include an argument's full value.
- Start a transaction for each write. Authenticate the account before setting
  the transaction-local actor. Keep credentials out of ordinary record APIs.
  An opaque ID never substitutes for authorization.
- Migrations run forward and preserve data. The rewrite is deployed.
  Add a new numbered migration for schema or grant changes.
- Fail closed on invalid configuration and missing credentials. No default
  credentials or public signup.
- Default to loopback. Only opt in to a wildcard listener inside an
  isolated container. Keep the host port on loopback or use an HTTPS
  reverse proxy without publishing the HTTP port. Keep `/healthz` local
  to the server. Use one application pool for
  authentication and archive operations. All roles read the shared fleet.
  Guest access requires both explicit server opt-in and current database
  consent. Only the CLI may change consent. Keep guests virtual and restrict
  them to designated fleet reads. Never retry failed credentials as a guest.
  Guest browser requests omit credentials. Keep account and settings routes
  protected and show the guest access warning to signed-in users too.
  Members and administrators also create and edit records. Reserve
  destructive actions for administrators. Authorize before parsing input
  or replaying a receipt. Use only
  `SHADETREE_DATABASE_URL` for each invocation. Clear inherited `PG*` settings
  once at the process boundary before pgx runs. The image runs `start` to
  migrate before serving. Keep `serve` free of migrations.
- Bootstrap the first administrator with explicit `--admin` and issue bearer
  tokens only on the CLI. Use `database.SetLocalOwner` only for migrations
  and CLI administration. Allow admin bearer tokens and browser sessions to
  manage users and invitations under the application login. Require an
  explicit role and a current account ETag for changes to existing users.
  Prevent self-demotion and self-disablement. Disable accounts in place
  and revoke their sessions, tokens and links in the same transaction.
- Apply `auth.Middleware` before reading protected bodies. Keep browser
  access opt-in under one configured HTTPS origin. Require a session cookie
  and explicit session ID on archive requests using browser authentication.
  A device is one revocable browser session owned by a local user. Enforce
  ownership of its signing credential in PostgreSQL. Use the session ID
  for device actions. Allow a browser to rename only its current session.
  Generate display labels at sign-in and enrollment. Keep them independent
  of authentication. Revoke sessions on the server without clearing cookies.
  A late response could erase a newer sign-in. Require recent passkey
  verification on that session to add or revoke keys. Bearer tokens cannot
  manage passkeys or sessions.
  Serve sign-in and the dashboard at the exact root `/`. Keep other UI
  pages under `/app/` and enrollment links at `/api/v1/auth/`.
  Keep the workshop name linked to `/`. Use the same vehicle picker on
  every signed-in page. Keep the tab's selection and thumbnail in settings.
  Use `app/capture.js` for **Photo**, **Measure** and **Fillup** in the
  header. Show them only to members and administrators. Require a vehicle
  choice when the page has no confirmed vehicle. A remembered selection
  can suggest one. Route photos to the job update, open fillup draft or
  vehicle upload. Keep measurements on the job when opened from work
  and fillups on the vehicle. Reuse the destination's editor and save locks.
  Return from Fillup to the view that opened or resumed it, including
  the selected lamp and timeline filters. Keep that destination with the
  browser history entry. Use the vehicle overview for direct entry.
  Keep the label toggle in the shared header. Use `.control-label` for
  optional captions and keep accessible names in both modes. Default to
  icons only on phones. Honor an explicit choice across widths and tabs
  in this workshop's browser profile.
  Keep **About Shadetree** at the bottom of the profile menu for members
  and administrators. Link the release tag in the build version and keep
  the exact commit separate.
  Group personal settings under `/app/preferences` and administrator
  settings under `/app/settings`.
  Use the same section navigation for both groups. Join the selected
  row to the pane on wide screens and show a separate index on phones.
  Keep CSS defaults and shared components in `app/styles.css`. Compose
  views from those classes before adding view rules. Use IDs for script
  and label targets. Apply `.icon` only to icons so charts keep their own
  sizing. Keep the neutral canvas independent of branding and vehicle colors.
  Use `app/components.html` and `app/icons.html` for shared markup. List
  each page's stylesheets in its `styles` block. Register embedded pages
  and assets in `server.browserRoutes`. Revalidate public static assets
  with content ETags. Keep rendered workshop pages under `no-store`.
  Use `app/format.js` for dates, quantities, money, counts and role labels.
  Keep it independent of page code. Preserve the source day and offset
  for observations and use the browser zone for filing times.
  Apply account date and time formats before rendering and after saving
  preferences. Default each to the device independently. Keep formatted
  text out of form values and API requests.
  Pair the shared `timestamp` button with `timestampChooser` in
  `app/timestamp.js` for Measure and Fillup. Keep the device time
  captured on opening through retries. Clear the clock on a day change.
  Keep date-only observations distinct from midnight.
  Pair distance inputs with the `distance-units` template and use
  `distanceUnit` in `app/distance.js` for new values. Prefer the vehicle's
  odometer unit, then the account preference, then the current reading.
  Leave unknown units unselected. Preserve saved and draft units. Changing
  a unit leaves the entered number alone.
  Render only public identity in embedded browser pages. Load private data
  through the protected API with the session ID discovered for that page.
  Stop pending work on a session change. Never replay it under a new login.
  Keep background checks from scrolling the page. Use `sectionLoader` in
  `app/shell.js` for independently retried sections and `pageAction` for
  actions that report failures at the top of the page. Return a focusable
  target from each section renderer, including for empty results. Give
  actions on rebuilt rows a stable key for the operation and record. Clear only
  the error the successful retry replaces.
  Use `onSave` from `app/forms.js` for form submissions and `runSave` for
  other writes. Lock the controls that share the write. Keep retry keys,
  versions and draft state with the operation that owns them.
  Use `pagedList`, `field` and `copyText` in `app/records.js` for paged
  sections, label and value rows, and clipboard actions with manual
  fallback. Follow the offsets returned by the API in both directions.
  Keep row preparation free of observer registrations. Use `fileThumbnails`
  from `app/media.js` to observe newly appended files and release replaced rows.
  Pair the shared `attachment-picker` template with `attachmentPicker` for
  job and vehicle files. Use `onFiles` for fillup photos. Preserve selection
  order and the bytes supplied by the browser. Lock the selection during
  retries and release local previews on removal, reset or session change.
  API recovery links require another account and a passkey verified on
  the issuing administrator's current browser session within five minutes.
  Show link secrets once in the configured origin's enrollment URL fragment.
  Keep secrets out of receipts and invalidate links on role or username changes.
  Consume a link in the same transaction that registers its key.
- Keep the installation in `site_settings` separate from outside workshops.
  Only administrators change it. Publish only the names, accent color and
  dedicated presentation images. Keep contacts and operating defaults
  behind authentication. Never serve archive media as public branding.
  Use the workshop name for passkey display and the configured origin
  for verification. A rename must preserve existing credentials.
- Scope `/me` and preferences to the authenticated actor. Use one
  `/api/v1/users/{id}/picture` route for reads and writes. All signed-in
  users can read pictures and edit their own. Require administrator access
  to edit another account's picture. Hide disabled users' pictures.
  Reuse the site PNG checks for square images. Require the picture's own
  ETag for every write, including the first upload.
  Preserve omitted and unrelated preference keys on PATCH and reset
  explicit nulls. Keep the complete custom vehicle order across fleet
  changes. Keep hidden IDs in their saved slots when reordering active
  vehicles. Selection history and the last context stay on the device.
  Keep picker tint local to the workshop's browser profile, shared across
  accounts. Never include vehicle or account data in that setting.
- Keep normal API writes under the login's own grants.
  Update grants to `SESSION_USER` in numbered migrations and check them
  with a real restricted login when changing queries.
- Use `database.CreateRecord` for retryable creates and `database.Write`
  for attributed edits. A full vehicle replacement requires the current
  profile version. Never build a replacement from the fleet summary.
  Keep the full garage name independent of model details. Use
  `vehicleDescriptions` in `app/format.js` and `adaptiveText` for the
  secondary line. Drop generation, trim, year and make before dropping
  the model. Show **Edit vehicle** under **Vehicle details** (`/details`)
  for members and administrators. Preserve factory
  specifications separately from later work. Keep codes as text.
  Stage vehicle edits and crops until the user saves the whole profile.
  Preserve untouched fields and both odometer checkpoint links.
  Keep display color independent of paint. Share the color field between
  workshop and vehicle editors. Keep an empty color distinct from black.
  Normalize validated sRGB hex to lowercase before retry hashing and
  storage. Select only a validated image
  attached directly to the vehicle. Hide both thumbnail IDs when the link
  or original is withdrawn. Use the shared browser image editor to crop
  profile pictures, workshop artwork and vehicle thumbnails. Keep archive
  uploads byte for byte and attach vehicle crops as separate files.
  Keep the vehicle fixed on PUT. Use PATCH for history reassignment.
  Keep fill and reading dates independent and check both versions before
  editing or moving a pair in one transaction.
  Keep a fill's reading on withdrawal and return its ID unless the caller
  explicitly requests both withdrawals with both versions. Check other
  active uses before withdrawing the reading.
  Use `workshop_calendar` for today's date, with UTC as the fallback.
  Keep unknown reading origins distinct from observed, reported and synthetic.
  Exclude synthetic values from fill links, current odometer ordering, service
  intervals and tire mileage. Show their origin in history.
  Use `latest_odometer` for the overview, service reminders and open
  tire installations. Use the higher value to break a tie only for
  same-day date-only readings in one unit after checking linked visits
  and events. Keep registration coverage and the active squawk queue
  consistent across views. Return activity instants in UTC.
  Keep source dates separate from filing times. Count an odometer reading
  shown with a same-day record only once in the timeline. Add a synthetic
  fixture for new vehicle records and evidence targets in
  `internal/api/activity_coverage_test.go`. Explain exceptions in the tests.
  Open work rows at `/app/work/{id}`. Keep the timeline filters on return.
  Follow explicit links for visit evidence. Distinguish each visit's
  squawk outcomes from the current restrictions on the vehicle.
  Scope browser fillup drafts to the account and vehicle. Keep original
  photos intact, preserve separate retry keys for the purchase, uploads
  and links, and resume writes only on explicit action. Let the user
  choose photo metadata and never invent a missing capture offset.
  Keep fillup pin editing independent of street tiles. Load MapLibre
  locally only for a selected position. Limit external requests to
  OpenFreeMap tiles and glyphs without credentials or a referrer.
  Use synthetic vector tiles in browser checks.
  Preserve the opening time and source zone across draft restores.
  Retain a fresh revision after completion or discard to block stale
  tabs. Exclude trips touching a fillup with ambiguous ordering.
  Keep trip warnings advisory and late suggestions from replacing edits.
- Keep the vehicle logbook separate from a job’s journal. A post and
  its job attachment links save together. Preserve the original author,
  file order and job on correction. Show linked measurements by filing
  time. Keep individual posts out of vehicle history and technician credit.
- A visit owns its performed services, participating accounts and squawk
  outcomes. Save them together. Credit only completed work. Preserve retired
  service names and disabled technician attributions in history.
  Require a retained, nonsynthetic outgoing reading when an open visit
  becomes complete. Preserve gaps in already completed history. Save
  outgoing mileage separately from confirming completion. Correct a
  linked reading against its own ETag and preserve its source time.
  Edit services and complete jobs against the full visit and its ETag.
  Keep notes and existing milestone credits on retained services.
  Require an explicit choice for a new fixed or one-time credit.
- Keep standalone expenses separate from fuel, registrations and workshop
  bills. Save a complete allocation with its visit. Require an exact sum
  in the visit currency. Use `work_costs` for reporting and count service
  credit independently of shares. Check that each saved visit and expense
  fits the PUT limit with four decimal places and JSON escaping.
- Compute service reminders from enabled rules and completed work. Rolling
  intervals follow the latest matching completion. Fixed and one-time
  milestones require explicit occurrence credit. Keep missing evidence
  unknown and compare converted distances before rounding. For rolling
  rules without credit, an anchor or explicit first limits, suppress the
  history warning only while every configured interval can be checked
  from new and none has been exceeded. Keep
  reminders read-only. Use `work.Schedule.Project` for both current and
  projected comparisons. Keep the recorded day, meter, credits and targets
  fixed during Look ahead. Project only for nonzero time or distance.
  Hiding the sliders keeps the projection. **Back to today** resets
  both sliders and closes the controls. Reject projections that change
  recorded reminders. Keep the collapsed bar on one line. Show today's
  date without repeating the odometer. On narrow screens, show nonzero
  offsets only in the collapsed bar. Show the projected date and mileage
  above the sliders when expanded. Keep date, mileage and renewal
  projections available with no service schedules. Symbols belong to
  workshop services. Only the
  vehicle's enabled schedules supply service reminders. Keep the service
  catalog workshop-wide. List disabled rules on each vehicle's schedule
  and join reminders by schedule ID. Share the vehicle banner and lamp
  panel across vehicle and work pages. Measure the panel only when visible.
  Share `app/vehicle-panel.html` and `app/vehicle-panel.js` across the
  overview, Fuel and Timeline. Keep all eight primary links visible with
  Work and Squawks at the upper right. Light Work only for started,
  unfinished visits. Keep the other lamps in equal columns. Leave unused
  cells at the end of the last row. Recalculate columns when labels change.
  Frame the selected lamp with the workshop accent. Keep warning colors,
  projected reminders and keyboard focus distinct from selection.
  Keep the header picker a single button, including the vehicle name.
  Link the vehicle name in the banner to the overview and lamps to their
  own paths under `/app/vehicle/{id}/` and `/app/work/{id}/`. Keep timeline
  filters in the fragment. Reserve fixed routes when naming custom lamps.
  Use service names for custom links and service IDs for credit queries. Define lamps, warning precedence, destinations and
  Look ahead summaries in `app/indicators.js`. Render and select lamps in
  `app/lamp-panel.js`. Derive squawk warnings from the vehicle's active
  queue or the job's loaded reports. Never read warning state from the DOM.
  Keep service reminder rows in lamp views and **All services**.
  Hide the empty **Open work records** section. Share **Add work record**
  between Work and service lamps due today or overdue. Hide it during
  projections. Suggest each due service once. Require explicit selection
  for performed work and never infer milestone credit.
  Load attachment and logbook lists only in **Files** and **Logbook**
  respectively. Keep **Add document** in Files. Share **Add logbook entry**
  between Logbook and Timeline.
  Group completed work by the current symbol. Compare historical intervals
  only within a single service ID. Keep overview costs separate by currency
  and count each completed visit once across its shares.
- Keep squawk decisions and timeline entries in one transaction. A visit
  never closes a request. Closure never releases a restriction. Require
  explicit release before withdrawing a restricted or grounded report.
  Enforce a shared vehicle for active visit attempts. Preserve the
  original vehicle and outcome after unlinking so either parent can move.
- Record each confirmed registration as a separate term. Attach notices to
  the expiring term and receipts to the new term. Use `registration_renewals`
  for fleet deadlines and the registration lamp. Use the term's `remind_on`,
  then the workshop warning period, then 30 days in the browser. Keep the
  warning separate from the deadline in Look ahead.
  A sticker without a start can extend the renewal
  deadline. It cannot prove current coverage or erase a recorded gap.
- Store one fleet event with zero or more vehicles. Save the complete list
  under the event ETag. Keep planned and actual dates separate, and each
  vehicle's plan, attendance and explicit reading links independent. Match
  fills and readings only within both actual local dates for attendees or
  vehicles with both flags unknown. Never infer start or finish roles from
  the order of those matches. Save explicit links with the event and preserve
  the reading when unlinking it. Keep shared evidence visible before vehicles
  are known. Link squawks, measurements, expenses and logbook entries through the event and
  vehicle pair even outside the dates. Event edits never act on squawks.
  Include both IDs for new consumers in `active_event_references`.
- Save the initial wheel set with the vehicle. Keep at least one owned
  set on active vehicles. Leave unknown layouts and installation dates
  unknown. Preserve the original wheel markings alongside typed dimensions.
  Keep disposed sets out of available equipment and retain their history.
- A mounting pairs a tire and wheel through storage. Only installations
  earn mileage. Derive the fitted set from open installations. A named
  change can affect just one position. Keep wheel layouts flexible, including
  dual rears. Check the equipment version after receipt lookup under the
  wheel history lock. Save all positions of one change together, closing outgoing
  periods first. Enter changes oldest first. Only the latest change on a
  vehicle can be undone or have its positions corrected. Keep outgoing
  periods closed at positions still affected by a correction. Compare
  known instants, otherwise local dates. Readings outside an installation
  leave distance unknown. Add documented starting distance once per tire.
  Round only after adding measured periods for each tire and rim.
  Keep a rim's fitting date through rotations and tire replacements
  within the same change. Show distance per rim or a range across the
  set. Keep the Wheels lamp at `/wheels` and the service symbol
  at `tires`. Use `relatedServices` for completed work by symbol.
  Only explicit links identify the equipment involved in a visit.
- Save an observation and its readings in one transaction. Use stable
  reading IDs and the set ETag for corrections and withdrawals. Preserve
  decimal scale, comparisons, trace findings, explicit false and zero.
  Share the Measure editor across the vehicle, timeline and work pages.
  Open corrections with a fresh set and ETag. Keep each original position,
  reading ID, link and unedited value. Confirm an interrupted PUT by
  reading the set back. Keep new metric and set receipts separate.
  Save a new job odometer reading and its empty checkpoint together.
  Check the visit ETag after receipt lookup.
  Require four positions for brake pad thickness. Share the wheel layout
  and reading grid across tire pressure, durometer and tread depth.
  Use fitted positions first. Require every selected position for pressure
  and allow spot checks for hardness and depth. Preserve readings by
  position when changing layouts. Keep recommended cold pressures, their
  unit and source on the vehicle profile. Preserve decimal scale across
  profile edits. Convert recommendations only for display and never
  prefill gauge readings. Reuse active metric IDs across pad depth and
  thickness labels and across tread depth labels.
  Keep oil analysis entry in the API and retain lab results in history.
  Keep retired metric definitions readable. Keep each saved set small
  enough to PUT the individual GET response with all assigned IDs.
  Recording a measurement never grants service credit.
  Keep DEF reports on measurement results. Only an explicit `def_report`
  affects the lamp. Save an optional observed odometer and evidence link
  with the set, preserving job checkpoints. Use the same report order for
  overview and history. Compare the original distance limit before rounding.
  Keep warnings visible without mileage. Never turn percentages into range
  or resolve a warning from a projection.
- Require admin access for the upload list and withdrawals. Withdraw with
  the current ETag and an attributed update to `deleted`. Retain original
  bytes, links and retry receipts. Include new consumers of odometer values
  in `active_reading_references` before allowing them to link readings.
- Bound HTTP work with timeouts, body limits, and validation. Trust forwarded
  headers only from configured proxies.
- Return only fixed `validation.Error` messages in 422 details. Log the
  registered route pattern, operation, cause, status and validated SQLSTATE
  for database failures. Keep the server-generated `X-Request-ID` on error
  responses. Never log a raw driver error, request URL or client-supplied ID.
  Distinguish server shutdown from a client disconnect. Return 503 for
  interrupted database work and previews. On handler panic, log code
  locations without arguments or panic values. Abort a started response.
- Keep secrets, session tokens, connection strings, VINs, plates, locations,
  request bodies, and documents' text, titles, and file names out of logs.
- Never commit real LubeLogger or Road Trip exports, receipts, photos, VINs,
  plates, location data, or documents' text, titles, or file names. Test
  fixtures are synthetic.
- Keep `deploy/compose.yaml` and `just backup-check` for legacy releases.
  Use `deploy/compose.rewrite.yaml` for fresh development installs.
  Keep `deploy/compose.dev.yaml` on `start` with its own PostgreSQL volume.
  Only the dump client for `just dev-clone` reads `DEV_SOURCE_DATABASE_URL`.
  Apply optional development identity overrides to the restored staging
  database before the swap. Keep ordinary `just dev` runs free of overrides.
  Run restores and database replacement over the local container socket.
  Never point automated checks at a real archive. Keep
  real deployment settings out of Git. Only the maintainer deploys.

## Checks and tests

- Use the recipes in `justfile`. `just ci` is the full local gate and must pass
  before every push. Do not rely on GitHub CI to find what can be caught locally.
- Run `just install-check` for changes to first boot, the rewrite stack or
  recovery. It creates and removes three disposable Compose projects.
- Keep the test names in `browser-check` and `preview-check` current.
  Both recipes require a passing result from the named test.
- `just preview-check` runs the native renderer tests in the isolated
  image as part of `just ci`. Keep both Dockerfile Go builders aligned.
  Use `scripts/build-image` for local, CI and published images. Build Linux
  amd64 and arm64 together and attest each published index by digest.
- `just ci` includes `just web-lint`, `just web-test` and `just browser-check`. Use Node.js
  with npm and Chrome or Chromium. Set `SHADETREE_TEST_CHROME` to select
  the executable. Keep locked browser tools under `tools/_web`.
  Keep rules that need no page in modules Node can import, as in
  `app/vehicle-order.js`, `app/fill-trip.js` and `app/fill-distance.js`.
  Test them under `tools/_web`. Keep workflows in `scripts/browser`
  independent. Use `driver.mjs` for browser setup, `interceptOnce` for
  interrupted requests and `checkPage` for overflow and axe-core checks.
  Test keyboard and touch behavior directly. Use `just browser-area media`
  to run one area and `just browser-check` for the complete set.
- Keep the local and GitHub gates equivalent. Add checks to `ci-go`,
  `ci-web` or `ci-images` so both gates run them. Pin Go and tool versions in module
  manifests, and keep tool dependencies out of the application module.
- `just lint` enforces GoDoc and error, context, resource, security, and structured
  logging checks through the pinned golangci-lint configuration. Do not add
  blanket exclusions for tests or existing code. A necessary `nolint` must name
  the specific linter and explain why the finding is safe to suppress.
- Keep every Go file, tests included, to 500 lines or fewer; `just lint`
  enforces it with revive's `file-length-limit`. When a file nears the limit,
  split it by concern instead of raising the limit.
- Write meaningful, preferably table-driven tests for changed behavior. Run tests
  with the race detector through the recipes.
- Use `dbtest.NewArchive` for migration and role changes. API template
  clones share roles and isolate data in separate databases.
- As layers arrive, cover real PostgreSQL migrations and constraints, importer
  repeatability on synthetic fixtures, anonymous denial, ordinary account access,
  expired or revoked tokens, and transaction rollback on failure.
- Keep action references pinned to commit SHAs, workflow permissions minimal, and
  secrets out of untrusted pull request runs.

## Change workflow

- Inspect the working tree and live branch/PR state first. Preserve unrelated
  user work. Group related tables and their API operations into one PR
  against `main` per workflow. Use focused commits within that PR.
  Stack dependent PRs on their predecessor. Never push directly to `main`.
- Make signed conventional commits (`feat:`, `fix:`, `docs:`, `refactor:`,
  `test:`, `chore:`) using your agent identity from global git configuration.
  Never set a repository-local git identity. Do not add co-author trailers.
- Never create or push `v*` tags, run `just release`, publish images or
  deploy. Only the maintainer runs `just latest` to publish. Use
  `just latest --dry-run` for readiness and `just publish-check` to test
  the publication logic offline.
- After `just ci` passes locally, push the branch and open a PR ready for
  review unless the user requests a draft. Report what you tested and any
  material limitations.
- Keep changes scoped. Do not reformat unrelated code, leave TODO comments, or
  disable checks to make a change pass. Fix issues or file a concrete issue.
- Update the README roadmap and affected docs when scope, behavior, or operator
  requirements change. Create new documentation files only when asked.
- When addressing review feedback, fix valid findings, reply with the commit and
  explanation, resolve addressed threads, and recheck live review state. Keep
  the PR description and validation claims accurate as the change evolves.
