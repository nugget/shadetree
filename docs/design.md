# Shadetree design

The web UI and API share one fleet, one permission model and one archive
of original evidence. This document describes the data model, contracts
and implementation decisions. See the [README](../README.md#scope) for
what you can do in the browser, the [operator guide](install.md) for setup
and the [roadmap](../README.md#roadmap) for the current scope.

## Fixed decisions

- One installation holds a fleet and local user accounts. A technician
  participates through a user account. A workshop can be an outside shop.
- PostgreSQL 19 holds the records and original media. The rewrite starts
  from an empty database. Earlier releases remain available in Git history.
- Use one Go archive binary with pgx, the standard library and go-webauthn
  for passkey verification. Isolate native media decoders in an optional
  private renderer. Keep the command boundary small. Pass cancellation,
  deadlines and authenticated identity into storage.
- Use the same domain types for Go and JSON. Check the field names, SQL
  types, precision and nullability against PostgreSQL. A single API action
  may write several related rows.
- Keep the original units, currency, local date and available precision.
  Display preferences never change the evidence. When an instant is known,
  keep the source time zone or offset too. Leave an unknown time absent.
- Retain original documents independently of interpretation. Associate
  evidence with the records it supports. Corrections replace the previous
  values in place. The archive keeps the creator and latest editor without
  retaining earlier field values. Withdrawals preserve the row and its
  relationships.
- Require authenticated API writes. Resolve the user, set the transaction's
  actor and let PostgreSQL stamp attribution. Reserve the owner role for
  migrations and administration. The service must authenticate the actor
  before asserting it to the database.
- Use synthetic fixtures only. The database used to explore the design and
  its vehicle rows are private. Only reviewed definitions and public
  installation defaults belong in the initial migration.

## Archive schema

Numbered PostgreSQL migrations define storage. The
[initial migration](../internal/database/migrations/0001_archive.sql)
includes column definitions, comments, relationships, reporting views,
a blank site settings row and
three editable starter services. It contains no accounts or vehicles.
The [initial grants](../internal/database/migrations/0002_api_access.sql),
[history grants](../internal/database/migrations/0003_fuel_history_access.sql)
and [media grants](../internal/database/migrations/0004_media_access.sql)
give the login the operations the API needs.
[Account roles](../internal/database/migrations/0005_account_roles.sql)
preserve existing access as the site adds read-only accounts.
[History reassignment](../internal/database/migrations/0006_history_reassignment.sql)
grants the login permission to correct the vehicle on fills and readings.
[Withdrawal](../internal/database/migrations/0007_archive_withdrawal.sql)
limits uniqueness to active fills and attachments. The application can
check for records using a reading through `active_reading_references`.
[Registration grants](../internal/database/migrations/0008_registration_access.sql)
cover terms, the renewal view and attachments to a term.
[Workshop grants](../internal/database/migrations/0009_workshop_history.sql)
add work history, squawks and a limited technician directory.
[Measurement grants](../internal/database/migrations/0010_measurement_access.sql)
cover metrics, sets, individual readings and evidence for both levels.
[Schedule grants](../internal/database/migrations/0011_service_schedules.sql)
cover vehicle rules, service milestone credits and handbook attachments.
[Event and logbook grants](../internal/database/migrations/0012_events_logbook.sql)
cover both records, their attachments and event links on squawks.
[Wheel and tire grants](../internal/database/migrations/0013_wheels_tires.sql)
cover equipment, mountings, changes, installations, mileage and receipts.
[Installation bounds](../internal/database/migrations/0014_wheel_distance_bounds.sql)
exclude readings outside a wheel's time on the vehicle from tire mileage.
[Expense and work cost grants](../internal/database/migrations/0015_expenses_work_costs.sql)
cover standalone purchases, their receipts, visit splits and the cost report.
[Vehicle appearance](../internal/database/migrations/0016_vehicle_appearance.sql)
adds a display color and restricts the thumbnail to a direct attachment on that vehicle.
[Preference grants](../internal/database/migrations/0017_user_preferences.sql)
give the application login read and update access to `users.preferences`.
[Browser access](../internal/database/migrations/0018_web_auth.sql)
adds a stable random account handle, passkeys, enrollment links and sessions.
[Session ownership](../internal/database/migrations/0019_session_ownership.sql)
links every session directly to its account and records when that browser
verified a passkey. [Workshop identity](../internal/database/migrations/0020_site_identity.sql)
extends the original installation row with contact fields and public artwork.
[User administration](../internal/database/migrations/0021_user_administration.sql)
grants access to account profiles and records which administrator issued a link.
[Session labels](../internal/database/migrations/0022_session_name.sql)
allow the application login to update the name of a signed-in browser.
[Profile pictures](../internal/database/migrations/0023_profile_pictures.sql)
add one optional PNG per user and expose its availability in the technician directory.
[Workshop calendar](../internal/database/migrations/0024_workshop_calendar.sql)
sets the reporting day and updates renewal deadlines.
[Current odometer](../internal/database/migrations/0025_latest_odometer.sql)
shares one meter reading across the overview, reminders and tire mileage.
The server migrates before startup by default. The runner checks file
names and their sequence. The earlier application's first file has a different name.

- **Vehicle history.** Separate the vehicle's identity from dated odometer
  readings. Retirement preserves history. A logbook entry can stand alone.
  Explicit links connect events to observations, even days after a trip.
- **Fuel.** Keep each transaction's volume, unit, cost and currency. Derive
  unit price. Preserve location evidence and station names at the time of
  purchase so later groupings can change without rewriting the record.
- **Work.** A squawk captures a concern. Its review date, appointment,
  deadline and restriction have independent meanings. A work record keeps
  the visit and both checkpoints. Services credited to completed work can
  satisfy rolling intervals or fixed milestones. Guides hold reusable tools,
  parts and instructions. A balanced cost split replaces the visit total
  in reports.
- **Registration.** Track [renewal deadlines](#registration-renewals)
  separately from current coverage. Keep the notice with the expiring
  term and proof of renewal with the new term.
- **Wear.** Track physical wheels, tires, mountings and time on the car.
  Missing readings can leave mileage unknown. Group measurements by
  observation. A single reading is a set of one. Preserve numeric scale,
  qualifiers and explicit negative findings.
- **Evidence.** Link one upload to several records with independent captions.
  A lab report can support a whole set of readings.
- **Accountability.** The writer sets `shadetree.user_id` locally in a
  transaction. The trigger maintains creator and latest editor. A client
  retry key belongs to the acting user and must identify the same request
  to return the original result. Every API creation uses this flow.

The [type audit](../internal/database/testdata/type-audit.sql) and
[field audit](../internal/database/testdata/field-audit.sql) read only the
catalog. Run them in a SQL client to inspect the design. The tests run the
same queries against each fresh migration.

### Record bindings

Each public record has an explicit Go type. For example, [fuel.Fill](../internal/fuel/fill.go)
defines the fields a client can replace. The create request can also
include a new odometer observation. Only the history response adds the
derived unit price. A database column alone never adds an API field.

For a new writable field, add a forward migration with the column and
grants, update the domain type and run `just bindings` and `just openapi`.
The [binding generator](../internal/store/bindgen/generate_test.go) uses
the Go fields and their JSON names to write [static SQL and pgx arguments](../internal/store/bindings_gen.go),
scan destinations and required grants. Register new records explicitly.
Mark fields fixed when they belong in an insert but must stay unchanged
on replacement. The generator also includes `vehicle_id` grants for
reassignment and `deleted` grants for withdrawal. Keep validation,
transactions, visibility, locking and derived data in the domain and store code.

The [catalog test](../internal/database/records_test.go) checks names,
types and nullability. The [grant test](../internal/store/grants_test.go)
compares actual insert and update permissions with the generated lists.
Exercise new fields through both the API and a direct read by column name.

The [archive checks](../internal/store/coverage_test.go) compare the startup
ownership list with the migrated tables and views. For each foreign key to
an odometer reading or event, they check the columns used by the active
reference view. The [vehicle history test](../internal/api/activity_coverage_test.go)
uses vehicle and attachment foreign keys to exercise timeline rows and
their evidence. Add a synthetic record for each new source. Explain any
exceptions in the test.

Preserve the order and JSON encoding of existing Go fields. Retry receipts
and ETags depend on the encoded values, including field order. Reordering
keys in a client request is safe because the API decodes it first.
The [compatibility tests](../internal/api/roundtrip_test.go) replay saved
receipts and compare ETags from earlier builds for each kind of record.

## Database privileges

One PostgreSQL login handles all API requests. The default setup lets it
assume the database owner with `SET LOCAL ROLE` for migrations and CLI
administration. HTTP account changes use the application's column grants.
The owner has no login. The server discovers
it from PostgreSQL and rejects a login that already inherits ownership.
Each migration grants access to `SESSION_USER`, the original login, even
when `CURRENT_USER` is the owner. A commit or rollback restores the login's
ordinary privileges before the connection returns to the pool.

This keeps accidental owner writes out of the API. A process with the
default credential can deliberately assume the owner role. For stronger
isolation, [run migrations separately](install.md#separate-migrations)
and keep that credential out of the server.

## Fleet API

The default listener is loopback. A [reverse proxy](install.md#https-reverse-proxy)
can terminate TLS and reach an explicit wildcard listener inside a private
container network. The server ignores forwarded headers. `GET /healthz`
accepts only loopback peers, uses the application pool and returns no data.
It needs no account, so Compose can check readiness before the first user
exists.

`GET /api/v1/vehicles` returns a `vehicles` array for any enabled account.
The default, `?status=active`, includes vehicles until the start of
`retired_on` on the workshop calendar, consistent with registration reminders.
Use `?status=retired` to find former vehicles and `?status=all` for both.
No selection includes withdrawn vehicles. Send no request body.

An empty result returns `{"vehicles":[]}`. The list sorts by display name
in PostgreSQL's `C` collation, then by ID. Keep the ID even when a name
looks unique.

Each [summary](../internal/vehicle/vehicle.go) includes the ID and display
name. It adds the vehicle type, make, model, trim, model year and odometer
unit when known. It includes the [icon and color](#vehicle-icons-and-colors)
when set.
The query leaves VINs, plates, serial numbers, notes and
ownership details in the archive.

### Account roles

One account has one role across the installation. All three roles can
read full profiles, history and original files. Technician participation
describes who performed work and carries no additional permissions.

| Role | Access |
| --- | --- |
| `viewer` | Read the shared archive, including private fields and downloads. Edit your own profile picture and preferences. |
| `member` | Also create and correct records, upload files, attach them and check the running build. |
| `admin` | Member access, plus managing accounts, editing workshop settings and artwork, listing uploads and withdrawing records. |

Create the first administrator with `user add NAME --admin`. The CLI
defaults to member. Both the API and `user set-role` require an explicit role.
The CLI can change a disabled account's role without restoring access.

The API authenticates and checks the minimum role before parsing a body
or looking up a record or retry receipt. Invalid credentials return 401.
An authenticated user with insufficient permissions receives 403.

`token issue` creates a random bearer token for an enabled user. PostgreSQL
stores its SHA-256 digest. Each request checks the credential and reads
the account's current permissions. The account has access until the first
of expiry, revocation or disablement. Tokens have no separate scopes.
An admin token can create another administrator and issue that account an
invitation. Treat it as full administrative access.

### User administration

Use `/api/v1/admin/users` with an admin bearer token or browser session.
GET lists all accounts by username, including disabled accounts. POST
creates a user without credentials. Send a unique `Idempotency-Key` and
a profile with `username`, optional `display_name` and `role`. The response
contains the account ID and a `Location` header. A retry returns the
same ID. The username is unique and case-sensitive.

GET `/{id}` returns the profile, `has_passkey`, an optional
[`picture_url`](#profile-pictures) and an ETag. A disabled account
includes a `disabled` timestamp. A live `pending_link` includes its ID,
expiry, recovery flag and issuing administrator ID when issued by the API.
Send that ETag in `If-Match` for every operation below. Re-read after a
change or a 412, including when a pending link has expired. Only PUT takes
a body.

| Operation under `/api/v1/admin/users/{id}` | Effect |
| --- | --- |
| PUT | Replace an enabled profile. Omitting the display name clears it. Changing username or role cancels pending links. |
| DELETE | Disable another user and revoke sessions, tokens and pending links atomically. Preserve the account ID, name, preferences, passkeys and work attribution. |
| POST `/enable` | Restore the saved role and allow new sign-ins. Revoked credentials stay revoked. |
| POST `/invite` | Issue an invitation for an enabled account with no passkey. |
| POST `/recover` | Issue a recovery link for another enabled account with a passkey. Only a browser session with passkey verification in the last five minutes can do this. |
| DELETE `/links/{link_id}` | Cancel the pending link for this account, including any enrollment in progress. |

The API prevents administrators from disabling or demoting themselves.
Writes lock both accounts in UUID order and recheck the administrator's
role. Two administrators cannot simultaneously remove each other's access.

Both kinds of link require `SHADETREE_WEB_ORIGIN`. A successful response
returns `id`, `url` and `expires` once. Only a digest of the fragment secret
is stored. Reissuing cancels the old link. Successful recovery replaces
passkeys and sessions in the registration transaction. Bearer tokens survive
recovery. See [managing users](install.md#managing-users) for delivery.

### Workshop identity

One installation has one workshop identity. Use `GET /api/v1/site` before
sign-in for the effective `name`, `short_name`, `accent_color` and same-origin
PNG paths. The name defaults to Shadetree, the abbreviation follows the name,
and the default accent is `#1f4a38`. The sign-in page uses the name, logo,
accent and icons. New passkey registrations use the full name as their
display label. Only the configured HTTPS origin determines the relying party.
The website URL and name have no effect on existing passkeys.

All signed-in accounts can read `GET /api/v1/site/settings`. It returns
only saved values and a quoted `ETag`. The initial response is `{}`.
Use the public identity for defaults. The remaining fields belong to
authenticated clients.

- For work receipts, use `address_line_1`, `address_line_2`, `city`, `region`,
  `postal_code`, `country`, `phone`, `email` and `url`. Keep postal codes and
  phone numbers as text. The website accepts HTTP or HTTPS without credentials.
  These values describe the installation. `/workshops` still lists outside shops.
- Set `time_zone` to an IANA name such as `America/Chicago`. The workshop
  day controls fleet retirement, registration deadlines, service reminders,
  the vehicle overview and the current odometer. It defaults to UTC.
  Changing the zone leaves source dates, instants and the database session
  time zone intact. Clients can also use it as a display or entry default.
- Use `registration_warning_days` as the lead time when a registration has
  no `remind_on`. Zero means the deadline itself. An absent value leaves
  the lead time to the client.

Administrators send `PATCH /api/v1/site/settings` with `If-Match`. Omit
fields to keep them and send `null` to clear them. Successful changes return
204. Read again to get the new version. A missing precondition returns 428
and a stale one returns 412. These rules also apply to image writes, using
the independent ETag of the target image.

`GET /api/v1/site/assets/{asset}` serves a public PNG. Use the returned
paths from `/site` and revalidate cached images. Administrators can PUT
PNG bytes to replace one image or DELETE its override. An unset `logo`
uses the `logomark`, then the `app-icon`. The `favicon` prefers the app icon,
then the mark. The two square marks can substitute for each other. The
[bundled icon](../internal/site/icon/icon.svg) supplies the final fallback.
The public images are separate from archive originals and attachments.
Only the pixels of a validated upload are published. Keep the source
artwork separately.

### Browser pages

When `SHADETREE_WEB_ORIGIN` is set, the Go server embeds the
[workshop pages](../internal/api/app) and [sign-in page](../internal/api/signin).
They use Go templates, CSS and JavaScript modules with no client build step.
The [browser route list](../internal/api/signin.go) registers the pages
and their public assets. A browser revalidates cached scripts and styles
on each visit. The server hashes embedded files at startup and returns
304 for a matching ETag. Gzip and uncompressed scripts have separate
validators. Rendered workshop pages use `no-store`.

`GET /` serves the workshop directly. The page checks the browser session
and shows either the passkey form or the fleet dashboard at the same URL.
A signed-out visit to a workshop page shows sign-in at `/`. After sign-in
the browser reopens just that page's path. Signing out returns to `/`.
The dedicated `/api/v1/auth/` page handles invitation and recovery links
and returns to `/` after enrollment.

Page requests carry no explicit session ID. Render only public workshop
identity into HTML. The [page script](../internal/api/app/shell.js) discovers
the session once per page, checks `/me` and reads protected data through the
API. It removes private content on sign-out or session rejection. Navigation
reflects the account role. The API authorizes every operation.
When a visible tab regains connectivity or a tab becomes visible, the
browser checks `/me` with the same session ID. A failed connection leaves
the current form and scroll position alone. A rejected session or changed
role locks the page. Reconnecting never submits a write.

The workshop name opens the fleet at `/`. Narrow screens use the short
name. The picker at the left edge shows the workshop mark for the fleet
and a thumbnail or initials for a vehicle. The fleet and header picker
share vehicle order, thumbnails and selection history. The vehicle page at
`/app/vehicle/{id}` keeps separate retry keys for each original and its
attachment until both writes succeed.

Once the browser identifies the vehicle, the overview, activity, files,
logbook and fuel summary load independently. Each section owns its retry
control. While a retry is pending, the button keeps keyboard focus and
ignores repeat activation. On success, focus moves to the recovered section
only if it was still on the button. A refresh after a save supersedes an
earlier read, including a late failure. On the fillup form only a successful
history read can establish that there are no earlier purchases.

The [save handler](../internal/api/app/forms.js) locks related controls
until a write finishes. During that time Escape leaves the dialog open.
The page owns the retry key, version checks and any draft. The
[record helpers](../internal/api/app/records.js) build label and value
rows, offer manual copying when clipboard access fails and load pages
through the section retry control. Appending a page keeps earlier rows
visible. Changing timeline filters clears results for the old selection.
File lists start observing thumbnails only after appending the current
page. A late response cannot register discarded rows for preview loading.

The account list retries independently of account changes. Opening an
account cannot clear a failed list refresh. A download error belongs to
the original's media ID and survives a list refresh until that download
succeeds or a new page message replaces it.

The [image editor](../internal/api/app/image.js) accepts files the browser
can decode. It draws the chosen region to a canvas and sends only the
resulting PNG. Profile pictures are square up to 640 pixels per side.
Vehicle thumbnails are square up to 512 pixels. Workshop artwork keeps up
to 2048 pixels per side and preserves the logo's aspect ratio. The editor
reduces large outputs to leave room for server re-encoding. **Add files**
continues to send the original bytes without conversion.

The canvas stays neutral in both color schemes. One workshop accent marks
primary actions. The public page templates pair `--accent` with black or
white `--on-accent` text, whichever has higher contrast. The settings
preview applies the same rule locally to the save button. Vehicle colors
and status indicators stay independent of the workshop accent.

A vehicle's display color surrounds its fleet tile image
and tints its picker row. The picker chooses text colors against the
blended row background. A check identifies the current destination
independently of color.

The [shared stylesheet](../internal/api/app/styles.css) orders the cascade
in three layers. `base` sets named colors, type, spacing and native control
defaults. `components` supplies classes such as `.stack`, `.fields`, `.panel`,
`.segments` and `.icon`. A segmented fieldset gives each labeled radio an
equal column. Apply `.icon` to individual SVG icons so charts keep their
own dimensions. The `views` layer positions these pieces on each page.
The header, vehicle picker and settings each keep their layout rules there.
The vehicle picker and profile buttons reach the screen edges. Each open
menu shares its outside edge with the button's visible outline. The picker
aligns its images and labels with the current selection in the header.

The picker saves its mode and two tint percentages in `localStorage` under
`shadetree.picker.tint`. The browser profile shares these values across
accounts on this origin. Only an explicit adjustment writes the key.
Vehicle order and account appearance remain [personal preferences](#personal-preferences).

The profile menu opens two groups of settings. Each section has its own URL.
On wide screens the selected row joins the section pane. Opening a group
selects its first section. Phones show the index first and open each
section on its own. Both groups keep the full header picker. It prefers
the selection in this tab, then the last selection for the account in
this browser. An explicit fleet selection takes precedence over a vehicle
in another tab. The picker reads the name and thumbnail from the protected
fleet data. A selected retired vehicle stays available above the active
list. Vehicle order shares that list with the picker and updates both
when the order changes. The engine outline has no data source yet.

| Group | Section paths |
| --- | --- |
| Personal settings · `/app/preferences` | `/profile`, `/appearance`, `/vehicles`, `/security` |
| Site settings · `/app/settings` (administrators) | `/identity`, `/contact`, `/defaults`, `/accounts` |

Append the section path to its group path. Accounts are at
`/app/settings/accounts`. Each workshop form sends only the
changed fields in its section with the version of the full settings record.

Members and administrators can open **About Shadetree** at `/app/about`
from the profile menu. `GET /api/v1/about` supplies the build and uptime.
Shadetree derives the release link from the tag in the build version
and the source address without contacting the forge.

See [workshop dashboard](install.md#workshop-dashboard) for recovery after
an interrupted upload.

### Browser authentication

Each signed-in browser is one device. A person can use a synced passkey
on several devices and sign out one without affecting the others. A device
name is a display label. Clearing cookies loses access in that browser.
Its session can remain in the list until it expires or the user revokes it.

The local user owns both sessions and credentials. Resolve the role and
account status through `sessions.user_id`. A composite foreign key ensures
that the signing passkey belongs to the same user. Every browser session
currently requires a passkey. The API treats `passkey_id` as optional
credential information. Use the session's `id` for all device actions.

The [sign-in page](install.md#browser-sign-in) and browser API share the
configured HTTPS origin. The hostname is the WebAuthn relying party ID.
[The verifier](../internal/passkey/passkey.go) requires discoverable credentials
and user verification. The provider controls generation, storage and sync.
PostgreSQL stores public verification data and a random 32-byte account handle.
It stores only digests of session and enrollment secrets.

All paths below start with `/api/v1`. Use the browser's native WebAuthn
JSON methods as in [the sign-in page script](../internal/api/signin/auth.js).
Read the invitation or recovery secret from the URL fragment and remove it
from the address bar, including when a second link opens in the same tab.
The web UI generates a browser label from a short list of browser and
platform names, with a generic fallback. The passkey label uses the
registration date. A browser may use a passkey from a different device
or provider. Neither label establishes identity. Clients that ask for
names should trim and validate them before prompting the provider, which
can save a passkey before the server accepts it. Each label needs 1 to 100
characters without control characters.

1. Send an empty POST to `/auth/login/begin`. For registration use
   `/auth/enroll/begin` with either the link secret in `X-Shadetree-Provision`
   or a session that verified a passkey within the last five minutes.
   The server checks that verification again when registration finishes.
2. Pass the returned `publicKey` options to the browser. POST the
   credential JSON and `device` to the matching `/finish` endpoint.
   Enrollment also requires a passkey `name`. Send no authorization headers
   on finish. The server binds the challenge to the initiating browser,
   purpose and prior cookie. It accepts one attempt within five minutes.
   Restart at begin after a failure. One process holds up to 1,024 pending
   challenges in memory. Anonymous sign-ins can use up to 992 slots,
   leaving 32 for authorized enrollment and recovery. Restarting discards them.
3. Sign-in returns `session_id` and replaces that browser's prior session.
   Adding another passkey preserves the current session. The browser holds
   the secret in a Secure, HttpOnly, SameSite=Strict `__Host-shadetree`
   cookie. Send the public UUID in `X-Shadetree-Session` with each archive
   or management request. On page load, GET `/auth/session` with the header
   set to `current` to recover the UUID. After a 401, stop pending writes.
   A stale tab must never replay an edit under a different account.

[HTTP middleware](../internal/auth/middleware.go) checks browser writes
against the configured Host and Origin and Go's cross-origin protection.
It resolves the current role on every protected request. Archive requests
without the session header require a bearer token. Mixing schemes fails.
Only browser sessions can manage the caller's own credentials and devices.
A 401 on an archive route advertises `Bearer`. Browser-only routes advertise
`ShadetreeBrowser` to direct clients to `/api/v1/auth/` for sign-in or
enrollment. They reject bearer tokens.

GET `/me/sessions` lists active devices. PATCH `/me/sessions/{id}` with
`{"name":"Workshop tablet"}` to rename the current session. Other session IDs
return 404. The label lasts for this sign-in. DELETE `/me/sessions/{id}` to
sign one out or `/me/sessions/others` to keep only this one. POST
`/auth/logout` to end the current session. GET `/me/passkeys` lists active
keys. PATCH `/me/passkeys/{id}` to rename one. DELETE on that path requires
passkey verification within five minutes on this session and revokes every
session started with that key. Activity and sign-ins on another browser
never renew that verification. To replace a lost last key, ask another
administrator for a [recovery link](#user-administration).

Revocation invalidates sessions on the server. Sign-out and passkey revocation
leave cookies untouched so a late response cannot clear a newer sign-in in
another tab. The next sign-in replaces the unusable cookie.

### Profile pictures

All roles can set their own profile picture. Anyone signed in can see it.
The header shows the account's initial until the picture loads. Select
your name in **Personal settings** to edit the picture. The header,
settings index and editor share one authenticated read of `/me/picture`
and refresh after a change. If a write loses its response, the editor
reads the picture again. It offers a retry only if the ETag still matches.
If the version changed, review the current image. If the read fails,
reload the page before editing again.

When a picture is available, `GET /api/v1/me`, the technician directory and
the administrator's user list and detail responses include `picture_url`.
Fetch this same-origin path (`/api/v1/users/{id}/picture`) with the usual
API credentials. A browser needs the session ID header as well as the
cookie. The path returns 404 if the picture is gone or the account is
disabled. Re-enabling the account restores access to the saved picture.

1. GET `/api/v1/me/picture`. The response contains the PNG (200) or an
   empty body (204) if you have no picture. Both include a quoted `ETag`.
2. PUT a square PNG to the same path with `Content-Type: image/png` and
   that tag in `If-Match`. Each side can be up to 2048 pixels. Both the
   upload and the re-encoded PNG must fit in 2 MiB. To remove the picture,
   send DELETE with `If-Match` and no body.
3. Success returns 204. Read the picture again for its current tag.
   A missing tag returns 428. A stale tag returns 412. Check the current
   picture before retrying.

The server saves only the re-encoded PNG. Replacement and removal discard
the previous image. Keep the source separately. Profile pictures never
appear in public site artwork or the archive upload list.

### Personal preferences

`GET /api/v1/me` returns the authenticated account's stable `id`, current
`role` and optional [`picture_url`](#profile-pictures). Use the installation
URL and account ID together to key local state across token changes.
All three roles can read and change their own preferences. The server
takes the account ID only from the authenticated request.

`GET /api/v1/me/preferences` returns the effective choices and a quoted
`ETag`. A new account receives the following defaults.

```json
{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[]}
```

- `appearance` accepts `light`, `dark` or `system`. In system mode each
  device follows its own appearance setting.
- `vehicle_sort` accepts `alphabetical`, `recent` or `custom`. The fleet API
  always returns display name and ID order. Apply the choice in the client.
- `vehicle_order` holds the complete custom sequence of unique, nonzero
  vehicle UUIDs. The sequence survives changes to the sort mode. A saved
  ID can be outside the current fleet and grants no access to a vehicle.

Send `PATCH /api/v1/me/preferences` with the quoted `ETag` in `If-Match`
and one `application/json` object up to 64 KiB. Send only the keys to
change. A `null` resets that key to its default. Unknown or duplicate
keys are invalid. The server saves all supplied fields together and
preserves other settings. For example, save the new order and select
custom sorting in one request.

```json
{
  "vehicle_sort": "custom",
  "vehicle_order": [
    "01947b6a-cb00-7000-8000-000000000002",
    "01947b6a-cb00-7000-8000-000000000001"
  ]
}
```

Success returns 204. Read again for the current tag. A missing tag returns
428. A stale tag returns 412. Read the latest settings and reconcile the
edit before retrying. The version covers this account's effective preferences.

For custom and recent order, show only vehicles in the current fleet
result. Append unranked vehicles in fleet order. A supplied `vehicle_order`
replaces the whole sequence. When dragging visible vehicles, keep hidden
IDs in their saved slots. For example, if B is retired and the saved
sequence is A, B, C, swapping A and C saves C, B, A.

**Personal settings → Vehicle order** saves each mode change or move
immediately. **Undo** is available while the page stays open. It uses
the same version check as a move. Switching modes preserves the custom order.

Remember the last context (the workshop or a vehicle) on the device
across restarts. Also keep a local list of explicit vehicle selections,
most recent first, in every sort mode. Opening the workshop leaves the
list intact.

### Error responses

JSON errors carry the HTTP reason in `error`. A 422 response includes a
`detail` that explains how to correct the entry. For example, an unknown
odometer unit returns `{"error":"Unprocessable Entity","detail":"odometer reading unit must be mi or km"}`.
Use the status code for control flow. The wording can change. Only
[validation errors](../internal/validation/error.go) supply public details.
Driver diagnostics and submitted values stay out of the response.

Each matched request gets a fresh `X-Request-ID` response header. The
server ignores incoming IDs. The request context carries a logger with
the same `request_id` and registered route pattern through authentication
and storage. Classify database errors at the API boundary using fixed
labels and validated SQLSTATE codes. Keep raw errors, URLs, account IDs,
record IDs and file details out of [request logs](install.md#request-failures)
at every level.

Server shutdown can interrupt database work or preview rendering while
the client is still connected. Return 503 in that case. A handler panic
returns 500 if no final headers have been sent. Once a response starts,
abort the transfer on panic so a partial document cannot look complete.
After an uncertain write, check the current version before repeating an
edit or reuse the original creation key and payload.

### API reference

Register archive routes in [`server.archiveRoutes`](../internal/api/api.go),
public identity reads in [`server.publicRoutes`](../internal/api/site.go)
and browser access in [`server.webRoutes`](../internal/api/web.go).
Describe their operations, headers, responses and synthetic examples in
the [OpenAPI 3.1 document](../internal/api/openapi.json). Run
`just openapi` to refresh `components.schemas` from the Go JSON types.
The route's minimum role supplies the human-readable description,
`x-shadetree-minimum-role` and the 403 response where applicable.
The [schema generator](../internal/api/schemas_test.go) maps dates and
UUIDs and decimal measurements to their wire formats. A vehicle creation
request excludes odometer and thumbnail links. JSON requests allow explicit
`null` for pointer fields. Responses omit those fields when their values are unknown.
`just test` compares the documented operations with the registered routes
and submits the write examples to the handlers against PostgreSQL.
The [route test](../internal/api/routes_test.go) checks both server modes.
Only the listed pages, assets, reference files and local probe can bypass
the route maps. Every JSON write must reject oversized bodies (413) and
unsupported content types (415). Versioned writes must also reject a
missing `If-Match` (428).

The binary embeds the document and [Scalar explorer](install.md#interactive-api-reference).
Requests use the current origin. The page disables credential persistence
and limits scripts and connections to that origin. No Node build or
separate documentation service is required.

To refresh Scalar, verify the [npm tarball](https://www.npmjs.com/package/@scalar/api-reference)
against its published `dist.integrity` before extraction. Copy its
`LICENSE` into [`internal/api/scalar`](../internal/api/scalar) and compress
`dist/browser/standalone.js` with `gzip -n -9` as `standalone.js.gz`.
Update the version and SHA-384 integrity value in [the page](../internal/api/scalar/index.html)
using the uncompressed script. Check a request and token clearing in a
browser before shipping an update.

### Vehicle profiles

All roles can read profiles. Members and administrators can create and
replace them. Profiles include private identifiers and notes. Keep them out of logs. Vehicle profiles have no DELETE route.

- `POST /api/v1/vehicles` creates a profile. Supply a new nonzero UUID in
  `Idempotency-Key` for each logical creation. A display name is sufficient,
  for example `{"display_name":"Example trailer"}`. A successful request
  returns 201, the new `id` in JSON and the profile URL in `Location`.
- `GET /api/v1/vehicles/{id}` returns the [writable profile](../internal/vehicle/vehicle.go)
  and its `ETag`. Retired vehicles remain accessible by ID. Withdrawn and
  unknown vehicles return 404.
- `PUT /api/v1/vehicles/{id}` replaces the **entire** profile. Edit the
  full GET result and send its quoted `ETag` in `If-Match`. Omitted
  optional fields clear their values. A missing tag returns 428. If the
  profile has changed, the server returns 412. Read it again and reconcile
  the edits. Success returns 204. Read again for a fresh tag.

For profiles, send one `application/json` object of at most 64 KiB with POST and PUT.
Use the exact field names. Unknown fields, duplicate names and trailing
JSON are invalid. Omit identity and attribution fields. A new vehicle
cannot reference existing odometer readings. New checkpoint and fill links
require an existing reading on the same vehicle. Withdrawal prevents new
links. An edit can keep or clear an earlier link. Invalid profiles return 422.

If a create response is lost, repeat the request with the same account,
key and profile. The [write transaction](../internal/database/write.go)
stores a receipt alongside the vehicle. The same typed input returns the
original ID, even after token rotation, an edit or withdrawal. Different
input for a claimed key returns 409. A failed transaction leaves the key
available. An uncertain PUT can be checked by reading the profile again.

### Vehicle icons and colors

Set `display_color` on POST or PUT to share one color across charts and
icons. Use six sRGB hex digits with a leading `#`, such as `#2764b2`.
Writes accept either case. The server uses lowercase for storage, reads,
retry receipts and ETags. The color is optional and independent of paint.

Use an opaque color picker. Convert wide-gamut selections to sRGB before
rounding each channel to eight bits. Apply opacity and contrast adjustments
in the client so different charts can share the same base color.

The workshop and vehicle editors share a color field. Its text input
distinguishes an empty value from black. Clearing an accent restores the
workshop default. Clearing a display color removes it. **Edit color**
reads the full vehicle and replaces it with its current ETag, changing
only `display_color`. The picker updates in place to preserve work in
other forms on the page.

In the browser, **Set thumbnail** creates a separate attachment named
`thumbnail.png`. The browser keeps both retry keys until the crop is
attached. It checks the selection against the current vehicle profile
before replacing it. A failed profile update can leave the crop attached
without changing the picker. Replacing a thumbnail keeps the earlier file.

To choose an attachment through the API, follow these steps.

1. [Upload an image and attach it](#media-and-attachments) using the
   vehicle's `vehicle_id`. Choose a JPEG or PNG up to 2 MiB, at most
   1024 pixels wide and high. For a larger photo, upload a small copy
   separately. The server checks the bytes when you select the image.
2. Read the full profile. Set `thumbnail_attachment_id` to the ID returned
   by `POST /api/v1/media-attachments` and PUT the profile with its
   current ETag. An image attached only to a fill or other history record
   needs its own direct link to the vehicle.
3. Download the image with `GET /api/v1/media/{thumbnail_media_id}/content`.
   Use `thumbnail_media_id` from the fleet summary and the usual token.
   The summary includes both IDs without the image bytes. The client can
   crop the same image to a square or circle. A centered subject works
   for both. Use the display name as a fallback and to label chart series.

Clear either field with `null` or omit it on PUT. Clearing a thumbnail
keeps the attachment. Withdrawing the link or original hides the thumbnail
from both reads and changes the profile ETag. Reattaching the same original
creates a new link that must be selected separately.

### Vehicle history API

All roles can read history, including records for retired vehicles.
Members and administrators can add or correct entries. A missing or
withdrawn record in the URL returns 404. An unavailable reference in
the submitted record returns 422 and names the field to correct. Use
the same JSON, authentication, retry and version rules as for profiles.

| Action | Odometer | Fuel |
| --- | --- | --- |
| POST a new record | `/api/v1/odometer-readings` | `/api/v1/fuel-fills` |
| GET, PUT or PATCH a single record | `/api/v1/odometer-readings/{id}` | `/api/v1/fuel-fills/{id}` |
| GET a vehicle’s history | `/api/v1/vehicles/{id}/odometer-readings` | `/api/v1/vehicles/{id}/fuel-fills` |

Each history page holds up to 50 entries in `readings` or `fills`. Newer
local days come first. Within each day, known instants sort newest first,
then date-only entries. Descending record ID breaks ties. When the response
includes `next_offset`, pass it as `?offset=50` (using the returned value)
to continue. Concurrent edits can shift later pages.

Use an entry's `id` to GET the individual record before editing. This
returns just the writable fields and a quoted `ETag`. PUT the complete
record with that tag in `If-Match`. Retain the vehicle ID. A correction
to a reading applies wherever that observation is linked.

### Vehicle overview and activity

All roles can read both endpoints for an active or retired vehicle.

`GET /api/v1/vehicles/{id}/overview` reports the workshop day, the
[current odometer](#current-odometer), the last completed work date
through that day and registration coverage. Retired
vehicles have no renewal projection. The vehicle's active squawks use
the fleet queue order and include closed requests with unreleased holds.

`GET /api/v1/vehicles/{id}/activity` combines work records, events,
measurement sets, squawks, logbook entries, odometer readings, fillups,
expenses, registrations and wheel changes. Each row gives the source
kind and ID for an individual GET. Text may be shortened. The row links
visible originals on the record, its displayed odometer reading and
individual measurements. Files attached only to the vehicle stay in its
file list. A withdrawn record or attachment disappears from these reads.

The activity list returns `at` and `recorded_at` in UTC.
The [browser formatter](../internal/api/app/format.js) displays observations
in the source zone with the offset at that instant. If the browser cannot
resolve the zone, it shows UTC and retains the source zone label. Filing
times use the browser's time zone. Wheel changes on the timeline and work
page use the same wheel directory.
The timeline uses the source's local day. Work uses completion or, if
missing, intake. Events prefer actual start, actual finish, planned start,
then planned finish. A registration uses its start, expiration or issue
date in that order. A visit shows the outgoing meter when present and
an event shows the incoming meter when present. A reading already shown
with a record on the same day needs no second row. Readings from other
days retain their place in history.

Filter by `kind` or four-digit `year`. Use `year=undated` for missing
days. Choose `sort=newest` (default) or `sort=oldest` for local dates
with undated records last. `sort=added` puts the most recently filed
records first, independent of their source dates. Each page returns up
to 50 rows and counts by kind and source year across the whole vehicle.
Follow `previous_offset` and `next_offset` with the same filters and sort.
An absent offset means there is no page in that direction. Zero returns
to the first page, including from a bookmark partway through a page.
The browser keeps the filters, order and offset in the URL fragment at
`/app/vehicle/{id}/timeline`. Work rows link to `/app/work/{id}` and
carry that fragment for the return trip. The work record supplies the
vehicle. A completion date marks a visit complete. Otherwise a start
date means in progress and a visit without dates is pending.

### Events and logbook

Use one event per vehicle for a road trip, track day or other outing.
A logbook entry can stand alone, including a photo or a note about the
vehicle before you owned it. Neither record earns service credit.

| Action | Event | Logbook entry |
| --- | --- | --- |
| POST with a fresh `Idempotency-Key` | `/api/v1/events` | `/api/v1/logbook-entries` |
| GET, PUT, PATCH or DELETE | `/api/v1/events/{id}` | `/api/v1/logbook-entries/{id}` |
| GET vehicle history | `/api/v1/vehicles/{id}/events` | `/api/v1/vehicles/{id}/logbook-entries` |

Start with a vehicle ID, a `kind` such as `road_trip` or `track_day` and
a `name`. Sites can use other kinds. Dates and checkpoints are optional.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000001",
  "kind": "track_day",
  "name": "Club day",
  "planned_start_on": "2026-01-15",
  "planned_finish_on": "2026-01-15"
}
```

Use the returned ID as `event_id` on a [squawk](#squawks) for that vehicle.
Set `event_phase` to `pre` for an inspection or `post` for a follow-up.
Omit the phase for an unphased concern. Rescheduling or finishing the
event leaves requests, deadlines and restrictions alone.

To record what happened, GET the event and PUT the complete record with
its quoted `ETag` in `If-Match`. Keep the plan and add `started_on` and
`finished_on`, even if both are the same day. Use `odometer_in_id` and
`odometer_out_id` for existing readings on that vehicle. Omitting an
optional field on PUT clears it.

- GET `/api/v1/events/{id}/fuel-fills` for purchases by that vehicle from
  the actual first local day through the last, inclusive. Missing either
  date returns an empty `fills` array. Overlapping events can show the
  same purchase. Correcting the dates updates the results immediately.
- Use `event_id` explicitly on a [measurement set](#measurement-records)
  or logbook entry and on an [expense](#expenses-and-work-costs) such as
  an advance entry fee. A pad check three days after the track day keeps its
  own observation date. A note on the track day can remain unrelated.
- Attach a route file or photo with `event_id`. For a dated photo entry,
  POST `vehicle_id` and `occurred_on`, then attach the original with
  `logbook_entry_id`. Each use can have its own caption.

Logbook entries accept an optional `title`, Markdown `body`, existing
`odometer_reading_id` and [local time](#local-dates-and-times) in
`occurred_at` and `time_zone`. Use `author_id` from the technician
directory to credit a contributor. Omit it for an unattributed entry.
An existing credit can remain after the account is disabled. The archive
records who filed and edited the entry separately.

Use [history pagination](#vehicle-history-api) for all three lists.
`events` sorts by actual start, falling back to actual finish, planned
start and planned finish, latest first with undated events last.
`logbook_entries` and `fills` sort by local day and time, newest first.
GET individual records before editing or [withdrawing](#withdrawing-records).

### Registration renewals

Use `GET /api/v1/registration-renewals` for sticker reminders. The
`renewals` array includes every active vehicle on the workshop calendar,
earliest deadline first. Unknown deadlines come last. Each row includes
the vehicle ID, display name and current profile plate when known.

- **Use `renew_by` for reminders.** A confirmed renewal advances the
  deadline to the later expiration unless a recorded start shows a gap.
  This also works when either or both terms lack a start date. A sticker
  can extend the preceding deadline without establishing current coverage.
  If two dated terms have a gap, the earlier deadline stays in effect
  until the next term starts. A sticker alone cannot fill that gap, even
  if it expires the day before the next term starts. When all terms have
  expired, the latest expiration remains the deadline.
  `days_until_renewal` is zero on the deadline and negative afterward.
  Use `remind_on` when present, then the
  [workshop warning period](#workshop-identity), then the client's own
  lead time. The server sends no notifications.
- **Use `current_expires_on` for the current term.** If that term ends
  December 31 and the confirmed renewal starts January 1, `renew_by`
  advances to the new expiration. A January 2 start leaves December 31
  as the deadline. `next_starts_on` shows the next known start.
- **Check `coverage_status` alongside the deadline.** A dated term
  covering today is `current`. The records can also show `expired` or
  `upcoming`. With only a future sticker expiration, coverage is `unknown`
  and the countdown is still available. A vehicle with no terms has
  `no_record` and no countdown. Missing dates alone cannot establish a lapse.

Read `GET /api/v1/vehicles/{id}/registrations` for up to 50 terms per
page, including history on retired vehicles. Follow `next_offset` as for
[other history](#vehicle-history-api). The `registrations` array sorts
newest first by start date, falling back to expiration then issue date.
Undated terms come last.

Use `POST /api/v1/registrations` for each confirmed term with a fresh
`Idempotency-Key`. A sticker is enough to record a known expiration.
Leave the start date unknown when the evidence omits it.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000001",
  "jurisdiction": "US-TX",
  "expires_on": "2027-12-31"
}
```

Attach a notice to the expiring term. A notice leaves the deadline
unchanged. Once renewed, record the new term with `starts_on` and
`expires_on` when known. `issued_on` records the issue date even if it
precedes the start. A term's `plate` records what the document shows
and leaves the profile unchanged. Keep the total `cost` and original
`currency` when known. [Attach the receipt](#media-and-attachments)
using the new `registration_id`.

Read `GET /api/v1/registrations/{id}` using a history ID, the
`current_registration_id` or the `renewal_registration_id` from the
renewal list. The latter identifies the term supplying the deadline.
Use its quoted ETag in `If-Match` for a complete PUT correction,
a [PATCH to move the term](#correcting-the-vehicle) or an administrator
withdrawal. A move keeps all documents with the term.

### Withdrawing records

An administrator can withdraw a mistake from the shared archive. GET the
individual record, then send DELETE to the same URL with the quoted `ETag`
in `If-Match` and no request body. Each URL starts with `/api/v1`.

| Record | Effect |
| --- | --- |
| `/services/{id}`, `/workshops/{id}` and `/metrics/{id}` | Retires a definition. Its name and past uses remain visible. |
| `/service-schedules/{id}` | Hides the rule and its attachments. Active milestone credit blocks withdrawal. Disable the rule to keep the credit. |
| `/work-records/{id}` | Hides the visit, its costs, service credit and attachments. Unlink measurements, mountings and wheel changes first. Readings and squawks remain. |
| `/squawks/{id}` | Hides the report and its attachments. Release any hold and correct active visit and measurement links first. |
| `/measurement-sets/{id}` | Hides the observation, all readings and their attachments. |
| `/measurement-sets/{id}/readings/{reading_id}` | Hides one reading and its attachments. Use the set ETag. Withdraw the whole set for its last reading. |
| `/events/{id}` | Hides the event and its attachments. Correct or withdraw active links first. Fills and odometer readings remain. |
| `/expenses/{id}` | Hides the expense and its attachments. Any linked event remains. |
| `/logbook-entries/{id}` | Hides the entry and its attachments. Any linked event and reading remain. |
| `/wheel-sets/{id}`, `/wheels/{id}`, `/tires/{id}` and `/tire-mountings/{id}` | Hides an unused record and its attachments. Retire used wheels and tires with PUT. |
| `/wheel-changes/{id}` | Undoes the latest swap on that vehicle. The previous assemblies must still be available. |
| `/registrations/{id}` | Hides the term and its attachments. The renewal list reflects the remaining terms. |
| `/fuel-fills/{id}` | Hides the purchase and its attachments. Keeps the reading by default. |
| `/odometer-readings/{id}` | Hides the reading and its attachments. An active fill, vehicle checkpoint or other record using the value blocks withdrawal with 422. Correct that record first. |
| `/media-attachments/{id}` | Hides one link. The original remains downloadable and can be attached again. |
| `/media/{id}` | Hides the original and every use of it. Subsequent downloads return 404. |

When a fill has a linked reading, the default DELETE returns its ID in
`Retained-Odometer-Reading-ID`. That reading still counts toward mileage.
If both entries were mistakes, GET both records and send
`DELETE /api/v1/fuel-fills/{id}?withdraw_odometer=true` with the fill's
quoted ETag in `If-Match` and the reading's quoted ETag in
`If-Match-Odometer`. Send no body. If there is no linked reading or
another active record uses it, the request returns 422. A failed request
leaves both entries intact.

A successful withdrawal returns 204. A missing tag returns 428 and a stale
tag returns 412. An unknown or already withdrawn record returns 404.
A retry of the original POST still returns the same ID. Use a fresh
`Idempotency-Key` to create a replacement.

The database retains the row, links, original bytes and the identity of the
administrator who withdrew it. There is no restore or permanent erasure
route. Withdrawal cannot recall existing downloads or remove backup copies.
Vehicles still use retirement to leave the active fleet.

### Correcting the vehicle

If a record was filed under the wrong vehicle, PATCH its individual URL
with `Content-Type: application/json` and its current quoted ETag in
`If-Match`. Members and administrators can make this correction. Send only
`{"vehicle_id":"01947b6a-cb00-7000-8000-000000000009"}` for a registration, a
standalone reading, a fill without a reading or an unlinked work record,
measurement set, event, logbook entry or expense.
A [squawk](#squawks) uses a reassignment decision with notes. Vehicle-specific
links can prevent a move even when the linked record has been withdrawn.

To separate a visit from its squawks, PUT the visit with `"squawks": []`.
The visit and reports can then move independently if no other links block
them. An attempt from a withdrawn visit also allows the report to move.
The archive keeps the earlier attempt and its outcome on the original
vehicle. Linking the same visit and report on another vehicle records a
separate attempt.

For a linked pair, GET the fill and its `odometer_reading_id` record.
PATCH the **fill** using the fill’s ETag in the header. Include the
reading’s ETag in the body, preserving its quotes. For example, a reading
with the illustrative tag `"abc"` would use this body.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000009",
  "odometer_reading_etag": "\"abc\""
}
```

Both move together or neither moves. Another link to the original vehicle,
such as an acquisition checkpoint, blocks the move with 422. A withdrawn
fill also keeps its link to the original vehicle. Its reading can serve a
new fill there, but moving the reading would break that earlier link. If the
reading belongs where it is, first PUT the fill with `odometer_reading_id`
cleared. GET the fill again and PATCH it alone.

A successful PATCH returns 204. IDs, attached evidence and original POST
receipts survive the correction. Each moved record gets a new ETag. A
stale version returns 412. Read both records again before retrying.

### Local dates and times

For new and replacement records, dates of actual work, purchases and
observations must fall between January 1, 1885 and tomorrow in the workshop
time zone, inclusive. The extra day allows for travel. The same rule covers
acquisition, first use, registration issue, actual event dates, tire
mounting and wheel or tire retirement. Plans, registration coverage,
expiration dates, reminders and scheduled vehicle retirement can extend
further into the future. A 422 response names the date to correct.
Existing records and exact retries of earlier creates keep their original
dates.

Use the local day on the receipt or observation. If the clock time is
unknown, omit `filled_at`, `observed_at` or `occurred_at`. An explicit midnight
is a real instant. A supplied `time_zone` must be an IANA name such as
`America/Vancouver` or a signed UTC offset such as `-08:00`.

For a known instant, the calendar day in that zone must match `filled_on`,
`observed_on` or `occurred_on` on the same record. Without a separate zone, the
timestamp offset determines the day. The API saves a nonzero offset in `time_zone`
because PostgreSQL returns the instant in UTC. For example,
`2026-01-01T23:45:00-08:00` comes back as `2026-01-02T07:45:00Z` with
`time_zone` set to `-08:00` and the original January 1 date.

## Vehicle and odometer records

A display name is enough to record a vehicle, including a trailer with
no meter. The vehicle's expected unit helps with new entries. Each
observation keeps its own unit, local day and optional instant and zone.
PostgreSQL stores four decimal places. Go rejects readings that would
overflow or lose precision. An observed zero is distinct from no reading.

Acquisition and retirement use explicit reading IDs. To record a vehicle
with its initial reading, the test creates the vehicle, records the
observation and links it back in one transaction. The database rejects
links to another vehicle's readings. Later observations leave the
checkpoints intact. Retirement preserves history. Withdrawing the vehicle
hides it and its readings until the vehicle is restored.

### Current odometer

The overview, service reminders and open tire installations all use
`latest_odometer`. Consider readings through the workshop day, excluding
withdrawn records. Compare timed readings by instant. An earlier instant
can have a later local date across the international date line.

A visit or event orders same-day readings when times alone cannot. A
date-only intake precedes its checkout even when a later instant has
already superseded that checkout. Compare the latest remaining date-only
reading with the source day of the latest timed reading. If that instant
appears on two source days, use the later day for comparison. A date-only
checkout on the earlier day cannot settle a conflict between those timed
readings. Filing order never settles a tie.

If all remaining readings are date-only and use the same unit, assume
the higher value came later. For example, 45,210 and 45,214 mi give
45,214 mi. Equal values in the same unit agree. Conflicting units,
different values at the same instant or a conflict between timed and
untimed readings leave the meter unknown. An open tire installation
still needs evidence beyond its own starting reading.

## Fuel fills

Record the pump unit on each fill. Use `L`, `gal_us` or `gal_imperial` even
when the odometer uses a different measurement system. Cost and currency
can each be unknown. The `fuel_fill_prices` view derives unit price from
the total and volume in their original units.

The [currency list](../internal/validation/currency.go) includes current and
historical codes from [SIX's ISO 4217 lists](https://www.six-group.com/en/products-services/financial-information/data-standards.html).
Refresh it when codes change. Keep the currency absent when unknown.

A fill defaults to a full tank with no break in fuel economy history.
`partial` and `fuel_economy_reset` can be set independently. Keep each
visit's station name, brand and optional location even after a rebrand.
Record card presence only when known, independently of the payment wallet.

To log an observation at the pump, include `odometer` on the fill POST.
The reading starts with the fill’s vehicle, day, instant and source zone.
One transaction saves both records and the retry receipt.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000001",
  "filled_on": "2026-01-03",
  "volume": 25,
  "volume_unit": "L",
  "cost": 42.50,
  "currency": "CAD",
  "odometer": {"reading": 12000, "unit": "mi"}
}
```

The receipt identifies the fill. GET that fill to find its
`odometer_reading_id`. You can also supply an existing reading ID on POST
or leave both fields out. Each reading can serve only one active fill on
the same vehicle. PUT can change or clear the link while preserving the
observation.
Each record keeps its own date and time. Correcting one leaves the other alone.

To correct both in one request, GET the fill and its linked reading. Edit
the two complete records and PUT the fill with its quoted ETag in
`If-Match`. Keep `odometer_reading_id` unchanged. Include the complete
edited reading as `odometer_reading` and its quoted ETag as
`odometer_reading_etag`. A stale version returns 412 and neither edit
is saved. Omit both extra fields for a normal fill edit.

Vehicle and event fill histories include the derived `unit_price` rounded
to four decimal places when cost is known. A linked `odometer_reading`
includes its own date, time and unit. GET the individual fill for its
writable fields and version. Use the fill ID to [attach a pump
receipt](#media-and-attachments). GET `/api/v1/fuel-fills/{id}/media-attachments`
to page through the files linked directly to this purchase, newest link
first. Fuel economy calculations remain outside this API.

The vehicle page links to `/app/vehicle/{id}/fuel` for history and
`/app/vehicle/{id}/fuel/new` for entry. The browser keeps one draft per
account and vehicle in IndexedDB. File objects live separately from the
fields so each keystroke writes only the smaller record. A revision check
prevents a stale tab from overwriting or submitting a newer draft.
Completing a fillup or discarding its draft removes the local fields and
photos and leaves a fresh revision marker. The browser ignores it when looking for a
draft to resume. It still checks the revision before writing, even in a
tab opened before the first edit.

Before submitting, the browser saves the purchase and separate retry
keys for the fill, each original and each link. A retry after a lost
response reuses those keys.
Reopening a draft never submits it. The fill and its optional reading
commit together. File transfers and attachments can finish later.

New drafts keep the device's local day, instant with offset and reported
time zone at page entry. Resuming in another zone preserves all three.
A selected photo time uses its own offset. A missing capture offset
limits that choice to the day. GPS supplies no zone. A manual time
correction records the supplied offset. A location request or history
response must not replace a later user choice.

The browser uses the vehicle's expected odometer unit first, then the
most recent linked reading. Pump units and currency come from recent
purchases when available. Suggestions for station and grade require a tap.
Nearby history and the position overlay use the latest 50 purchases. The
browser ignores known accuracy radii over 100 m for nearby matches.
Station suggestions come only from these purchases.

After a position is available, the thumbnail and pin editor share one
MapLibre renderer. Its north-up map uses OpenFreeMap vector tiles and
glyphs. Only the fillup page and map worker allow connections to
`https://tiles.openfreemap.org`. The browser omits credentials and
referrers. Keep the provider and style in `street-map.js`. The local
overlay owns distances, accuracy, history and editing, including while
tiles load or when only the grid is available.

To update [MapLibre GL JS 6.23.1](https://www.npmjs.com/package/maplibre-gl/v/6.23.1),
verify the npm tarball against its published `dist.integrity`. Copy
`LICENSE.txt` and compress the unmodified `dist/maplibre-gl.mjs` and
`dist/maplibre-gl-worker.mjs` with `gzip -n -9` into
[`internal/api/maplibre`](../internal/api/maplibre). Update the SHA-256
checks for both uncompressed modules in `browser_test.go`. Run the
browser workflow with its synthetic tile and check both themes with live
tiles before shipping an update.

Trip distance uses the immediately preceding fillup in that page.
Skip a missing or differently dated reading. Same-day purchases need
distinct instants to establish their order. Exclude trips touching an
ambiguous purchase without joining the stops on either side.
Convert distance units before subtracting. The typical trip
is the median of up to 12 recent positive distances between consecutive
full tanks with no recorded gap. Require at least three comparisons.
Warn on an unchanged or decreasing reading. Flag trips above twice the
median or below a quarter of it unless the user marked a gap. Skip the
short-trip warning after a partial fill. These checks are advisory.
The browser sends the entered values and never stores a calculated trip.

The browser reads capture metadata locally with [exifr 7.1.3](https://www.npmjs.com/package/exifr/v/7.1.3).
To refresh it, verify the pinned npm tarball against its published
`dist.integrity`. Copy `dist/lite.esm.js` and `LICENSE` unchanged into
[`internal/api/exifr`](../internal/api/exifr). Test camera dates, offsets
and GPS fields in the browser workflow before shipping an update.

## Workshop history

Use `/api/v1` before each path below. All roles can read this history.
Members and administrators can write it. Use a new `Idempotency-Key`
for each POST. GET an individual record before changing it and put its
quoted ETag in `If-Match`. After a change, read it again for the new tag.

### Services, workshops and technicians

GET `/services`, `/workshops` or `/technicians` for `entries` ordered
by name and ID. Use the ID to link a record. An `inactive` entry still
identifies earlier work. New links require active entries.

POST a `name` and optional `description` to `/services` for work the
site wants to track. POST a `name` and optional `notes` to `/workshops`
for an external provider. Append `/{id}` to read or replace one active
entry. Renaming it changes the label everywhere. An administrator can
retire it with DELETE.

The technician directory uses the account display name or, when blank,
the username. Disabled accounts stay visible for attribution. The
directory exposes no preferences, tokens or account administration.

### Squawks

POST `/squawks` with a vehicle ID and summary. The authenticated user
becomes the reporter. Use `origin` to distinguish an `operator` report
(the default), a `vehicle` indication, a `maintenance` finding or an
explicit request prompted by a `schedule`. Keep the original symptoms
in `notes`. Link an existing reading with `odometer_reading_id`.
An exact observation time requires its [local date](#local-dates-and-times).
To plan for an [event](#events-and-logbook), include `event_id` and
optionally `event_phase` (`pre` or `post`). Keep both on PUT to preserve
the link and its purpose.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000001",
  "summary": "Oil service reminder",
  "origin": "vehicle",
  "observed_on": "2026-04-01",
  "due_on": "2026-04-30"
}
```

GET `/squawks` for the fleet queue. It includes open reports and closed
reports with an outstanding hold. Groundings come first, then restrictions,
then advisories. Within a group the earliest deadline comes first.
`vehicle_impact` shows the strongest outstanding hold on that vehicle.
GET `/vehicles/{id}/squawks` for history including closed requests, newest
first. GET `/squawks/{id}` for the timeline and linked work record IDs.
The ETag covers both. Read the detail again after linking or withdrawing a visit.

PUT replaces the report and plan. Send the original report fields,
any revised plan and a `reason` for the timeline. Keep the vehicle ID.
Omitted optional fields clear. Leave out the timeline, work IDs, impact,
restriction, progress and server attribution. Assign a follow-up owner
with `assigned_to` and a planned shop with `workshop_id`. The appointment
(`scheduled_for`), completion deadline (`due_on`) and review date
(`review_on`) are independent. A meter review target requires both
`review_odometer` and `review_unit` (`mi` or `km`).

PATCH `/squawks/{id}` with one `kind` and explanatory `notes`.
The server saves the decision and its dated, attributed timeline entry
together. The original report starts as `reported` and `advisory` unless
the reporter supplies a restriction.

| Kind | Additional fields and effect |
| --- | --- |
| `observation` or `finding` | Appends notes without changing progress. |
| `progress` | Set `status` to `accepted`, `scheduled`, `in_progress`, `deferred` or `monitoring`. |
| `closure` | Set `disposition`, for example `repaired` or `no_fault_found`. A hold stays in force. |
| `reopening` | Returns a closed request to `reported`. The timeline retains the previous outcome. |
| `restriction` | Supply `impact` (`restricted` or `grounded`) and `restriction` describing the limits. A new hold requires a new release. Release a grounding before reducing it. |
| `release` | Records who lifted the current hold and when. Other holds remain in force. |
| `reassignment` | Supply a different `vehicle_id`. Release any outstanding hold and unlink the reading and event first. Linked history can prevent the move. |

### Work records

POST `/work-records` to save one job and its links together. Include
`vehicle_id`, `summary` and `provider_kind`. For `in_house` work,
`technicians` lists participating account IDs. The writer receives no
automatic credit. For `external` work, include `workshop_id` when known.
Use `unknown` when the evidence omits the provider.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000001",
  "summary": "Oil and filter service",
  "provider_kind": "external",
  "started_on": "2026-04-15",
  "completed_on": "2026-04-16",
  "services": [{"service_id": "01947b6a-cb00-7000-8000-000000000020"}],
  "squawks": [{"squawk_id": "01947b6a-cb00-7000-8000-000000000023", "outcome": "Service completed"}]
}
```

Use `odometer_in_id` and `odometer_out_id` for existing readings on
the vehicle. Either can be unknown. Keep `invoice_number` as printed,
including leading zeros. Record the owner’s total `cost` in the original
`currency`, even when zero. `work_kind` and `expected` describe the
overall visit. Attach invoices or photos using `work_record_id`.

Each squawk can have several attempts across visits. Keep failed attempts
and their outcomes too. A visit leaves the report open. Read the squawk
again after linking a visit, then PATCH a closure if appropriate.

GET `/work-records/{id}` for the editable visit and PUT its full
replacement. The version covers the visit, services, technicians, squawk
outcomes and cost splits. Repeat each existing list or send `[]` to clear
it. Restoring a service, technician or squawk link retains its original
ID and creator. A changed cost allocation replaces the whole split.

All roles can page through the following GET routes under
`/work-records/{id}/`. Follow each list's own `next_offset` after 50
entries. Only explicit links count, even when several visits share a day.

| Route suffix | Records |
| --- | --- |
| `measurement-sets` | Linked observations and their individual results. |
| `squawks` | Current reports, including closed reports. Read the visit for its own outcomes. |
| `wheel-changes` | Changes linked to a service on this visit. |
| `tire-mountings` | Tire and wheel pairings linked through a performed service. |
| `media-attachments` | Files on the visit, intake and outgoing readings, linked squawks, measurement sets, individual results and service mountings. Each visible link keeps its own caption and destination. |

GET `/vehicles/{id}/work-records` for jobs, newest completion or start
first. GET `/vehicles/{id}/service-credits` for services performed on
completed jobs. A credit links the visit, service, completion date and
outgoing reading, falling back to intake. Follow `next_offset` on
vehicle histories as for [fuel fills](#vehicle-history-api).

## Expenses and work costs

Work records and expenses must fit in 64 KiB both as submitted and as
returned by the individual GET. An oversized request returns 413. If the
stored amounts with four decimal places or escaped text would push the
response over the limit, POST or PUT returns 422 and saves nothing.
Shorten the notes or combine shares with the same classification.

Keep each cost with the transaction that incurred it. Fuel, registrations
and shop visits already hold their totals. For a separate purchase such
as an extended warranty, POST `/api/v1/expenses` with a new
`Idempotency-Key` and a body like this one.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000001",
  "incurred_on": "2026-03-01",
  "description": "Extended warranty",
  "category": "Warranty",
  "cost": 1250,
  "currency": "USD",
  "expected": true
}
```

The vehicle, local transaction day and description are required. Coverage
can start later. Choose a `category` for the garage. Include `vendor`,
`payment_source`, `payment_wallet`, `card_present` and `notes` as known.
Use a card nickname and omit account numbers. Zero means free. Omit an
unknown cost, currency or expectation. Use an original ISO 4217 currency
code. An optional `event_id` links the purchase to the same vehicle even
outside the event dates.

GET `/api/v1/vehicles/{id}/expenses` for standalone purchases, newest
transaction day first. Follow `next_offset` to continue. Use the returned
`id` as `expense_id` on a receipt. GET `/api/v1/expenses/{id}` for a full
replacement with PUT and the current ETag. Clear the event link before
[moving the expense](#correcting-the-vehicle). Its receipts follow it.

For one shop invoice that covers both an oil change and an unexpected
repair, add these fields to the [work record](#work-records).

```json
{
  "cost": 85.25,
  "currency": "USD",
  "work_kind": "mixed",
  "splits": [
    {"amount": 65.25, "work_kind": "maintenance", "expected": true},
    {"amount": 20, "work_kind": "repair", "expected": false}
  ]
}
```

Leave out `splits` when the allocation is unknown. Otherwise supply the
total and all shares together. Amounts must be nonnegative and add up
exactly in the visit currency, with up to four decimal places. A share
can specify `maintenance`, `repair` or `modification` and independently
say whether the cost was expected. Omitted classifications stay unknown.
The visit keeps one invoice, payment and set of service credits.

GET `/api/v1/vehicles/{id}/work-costs` to total workshop spending. Each
`work_costs` row includes `work_record_id` and `split_status`.

| Status | Amount to count |
| --- | --- |
| `unsplit` | The visit cost once, if known. |
| `split` | Each share once. The visit total is already accounted for. |
| `unbalanced` | The visit cost once, if known. Review the existing allocation. |

Follow `next_offset` even if a visit spans two pages. Sum known costs
separately for each currency. Count distinct visit IDs to count jobs.
Completed visits appear newest first. Open jobs come last and omit
`completed_on`. Exclude those rows for a completed-work report.

## Service schedules

Use `GET /api/v1/service-reminders` to see the next service targets for
the active fleet. Each enabled rule produces a reminder unless the service
has retired or its one-time milestone is complete. Reading this list never
creates a squawk. To request work, [file a squawk](#squawks) with
`origin` set to `schedule`.

### Define a vehicle rule

Use the [usual creation key and version headers](#vehicle-profiles).
POST `/api/v1/service-schedules` with an active service and vehicle.
For example, to keep a factory schedule with a first milestone at 30,000
miles and another every 20,000 miles, send this request.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000001",
  "service_id": "01947b6a-cb00-7000-8000-000000000020",
  "source": "manufacturer",
  "schedule_kind": "fixed",
  "first_distance": 30000,
  "interval_distance": 20000,
  "distance_unit": "mi",
  "enabled": true
}
```

Keep `manufacturer` and `owner` rules separately. Each defaults to
disabled. Enable the ones you follow. Attach the handbook or other source
using `service_schedule_id` and keep the page number in `notes`.

Use positive whole months and positive distances. Include `distance_unit`
(`mi` or `km`) only with distances. If either `first_months` or
`first_distance` is set, only the specified first limits apply on the
initial cycle. Otherwise use the regular intervals. Calendar targets
start at `anchor_on` or the vehicle’s `first_in_service_on`. Clamp to the
last day of a short month. The acquisition date never starts a schedule.

| Kind | How to credit it | Next target |
| --- | --- | --- |
| `rolling` | Include the matching `service_id` on completed work. | Add `interval_months` to completion and `interval_distance` to the outgoing reading, falling back to intake. An oil change at 9,200 miles resets a 5,000-mile interval to 14,200 miles. |
| `fixed` | Include the rule ID and one-based occurrence on the performed service. | Advance from the original targets by the highest credited occurrence, even if performed early or entered out of order. |
| `one_time` | Credit occurrence 1. | Use first limits only. The reminder disappears on completion. |

For the example above, include the following entry in a completed visit’s
`services` list. This moves the target to 50,000 miles even if the
visit ended at 29,000. A rolling rule for the same service also gets
credit. A visit can specify one milestone per service. Another retained
visit cannot claim the same occurrence.

```json
{
  "service_id": "01947b6a-cb00-7000-8000-000000000020",
  "service_schedule_id": "01947b6a-cb00-7000-8000-000000000040",
  "occurrence": 1
}
```

GET `/api/v1/vehicles/{id}/service-schedules` lists up to 50 rules in
`schedules`, enabled first. Follow `next_offset`. GET and PUT
`/api/v1/service-schedules/{id}` to read and replace a rule on its
original vehicle and service. Disable a rule with milestone credit
before switching to a new policy. Credited targets cannot be rewritten.
To correct a credit, PUT the complete work record with the corrected
pair, or omit both fields to remove only that milestone attribution.

### Read the reminder list

`reminders` is ordered by vehicle name and ID, then service name and rule
ID. `as_of` is the workshop day. Only completed visits and observations
through that day count. Use intake only when the visit has no outgoing
reading. A future-dated outgoing reading leaves the rolling distance
target unknown while the completion date still sets the calendar target.
`due_on` is a local date. `due_odometer` uses
the schedule unit. Check `observed_on` for the age of the latest meter
reading, which retains its original unit. Comparisons use exactly
1.609344 kilometres per mile before rounding displayed targets.

A reached limit is `due` and a passed limit is `overdue`. Either a date
or a distance suffices. Otherwise the status is `upcoming` when all
applicable limits can be checked, or `unknown` when evidence is missing.
See [current odometer](#current-odometer) for conflicting readings.
A rolling rule with no completed work needs explicit first limits or an
anchor to establish a first cycle. An incomplete archive alone cannot do that.

## Wheels and tires

A **mounting** lasts from the time a tire goes onto a rim until it comes
off that rim. An **installation** lasts while the assembly occupies one
position on a vehicle. A track tire can stay mounted all winter in storage
without accumulating any distance.

Use these collections under `/api/v1`. GET lists retained items, including
retired ones. POST with a fresh `Idempotency-Key` creates one. Append
`/{id}` to GET the editable record and its ETag, PUT a replacement or
DELETE an unused record.

| Collection | What to record |
| --- | --- |
| `/wheel-sets` | A name such as Street, Rain or Track. The usual `vehicle_id` is optional. |
| `/wheels` | One rim with a name, optional `wheel_set_id`, marked size and serial number. |
| `/tires` | One physical tire with a name, marked size and optional `tin`. Identical markings can belong to different tires. |
| `/tire-mountings` | A fixed `wheel_id` and `tire_id` pair. Omit `mounted_on` if unknown. Leave `dismounted_on` empty until the tire comes off the rim. |

### Record a swap

Enter changes oldest first for each vehicle, including same-day swaps.
POST to `/api/v1/wheel-changes` with a fresh key. List only affected
positions. For example, the following change replaces both front wheels
at one odometer reading. Substitute IDs from your archive.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000001",
  "performed_on": "2026-01-02",
  "odometer_reading_id": "01947b6a-cb00-7000-8000-000000000002",
  "positions": [
    {
      "position": "left_front",
      "wheel_id": "01947b6a-cb00-7000-8000-000000000082",
      "tire_mounting_id": "01947b6a-cb00-7000-8000-000000000084"
    },
    {
      "position": "right_front",
      "wheel_id": "01947b6a-cb00-7000-8000-000000000092",
      "tire_mounting_id": "01947b6a-cb00-7000-8000-000000000094"
    }
  ]
}
```

Use consistent position names, including `right_rear_outer` where needed.
A rotation lists each wheel at its destination. The change closes all
outgoing periods before installing the incoming wheels. All positions
succeed or fail together. Include the current mounting when one exists.
Omit the reading when unknown. A supplied `wheel_set_id` must contain
every incoming wheel. Later regrouping leaves history intact.

A wheel can move to another vehicle at the instant it comes off the first.
The two periods cannot overlap. Shadetree compares exact times when both
are known and uses local dates otherwise. A date-only handoff can happen
on the same day.

To remove a wheel for storage, use `{"position":"left_front","remove":true}`.
To replace the tire on that rim, first record the removal, PUT the old
mounting with `dismounted_on`, then create a new tire and mounting and
record the installation. Both changes can use the same day and reading.
Set `retired_on` on the old tire to keep its history.

A change can stand alone or link to a performed service on the vehicle
with `work_record_id` and `service_id` together. A mounting can link to
the individual `work_record_service_id` from the vehicle's service credits.
Only completed work earns credit. Unlink the change or mounting before
removing the service from the visit.

GET `/vehicles/{id}/wheel-changes` for the vehicle's latest changes first.
GET `/wheel-changes/{id}` and use its ETag to correct dates, meter links,
notes or service links with PUT. Keep the same vehicle and preserve order.
Only the latest change can have its positions corrected or be withdrawn.
You can correct the incoming wheel even if the outgoing wheel is now
on another vehicle. Omit a position to restore its previous assembly.
Withdrawal restores all previous positions. Both operations fail if
an assembly they need to restore is unavailable.

### Read tire mileage and evidence

- GET `/vehicles/{id}/wheel-installations` for current positions followed
  by history. Follow `next_offset` here and on the changes list.
  `from_reading_id` and `through_reading_id` identify the evidence for
  `distance_km`. An open period uses the [current odometer](#current-odometer).
  Both readings must fall within the installation period, including its
  endpoints. Missing, ambiguous, reversed or out-of-period evidence leaves
  distance unknown. Reading IDs stay visible for corrections. Editing a
  reading or a checkpoint recalculates the distance.
- GET `/tire-mileage` for each tire's `known_miles` and `known_km`, rounded
  once after summing measured periods. Check `incomplete` before quoting a
  total. No measured periods means both totals are absent. A measured zero
  remains zero. `installed` shows whether the tire is on a vehicle.
- Attach a receipt using `tire_id` or `tire_mounting_id`. GET
  `/tires/{id}/media-attachments` for both kinds of evidence even before
  installation. A vehicle's attachment history includes each link once
  when the tire or mounting has been used there.
- Use `tire_id` on a [measurement](#measurement-records) for tread depth
  or durometer readings, including checks between track days.

## Measurement records

Save the readings taken together in one set. A single spot check is a
set of one. A later check gets its own set, even on the same day. Each
URL below starts with `/api/v1`. Use the [usual creation key and version
headers](#vehicle-profiles).

GET `/metrics` for the site's definitions, including inactive ones.
POST `/metrics` with a `name`, optional `description` and `result_kind`
of `numeric` or `boolean`. GET and PUT `/metrics/{id}` to correct an
active definition. Its result kind is permanent. Retiring a metric
preserves existing results and allows corrections to them.

POST `/measurement-sets` with the vehicle, local observation day and
one or more readings. The server saves all of them together. For a lab
panel, use the sample date and the vehicle's odometer at collection.
Record miles on the oil as a separate metric only if known. Use the
sample column for readings. Keep report dates, reference ranges,
historical averages and recommendations with the original report.
A report can be the evidence for the entire panel.

```json
{
  "vehicle_id": "01947b6a-cb00-7000-8000-000000000001",
  "observed_on": "2026-06-10",
  "readings": [
    {"metric_id": "01947b6a-cb00-7000-8000-000000000041", "value": 0.0100, "unit": "ppm", "qualifier": "<"},
    {"metric_id": "01947b6a-cb00-7000-8000-000000000042", "unit": "%", "qualifier": "TR"},
    {"metric_id": "01947b6a-cb00-7000-8000-000000000043", "value": 0.00, "unit": "%"}
  ]
}
```

Use the original unit for numeric readings. A bound needs its value.
A trace finding uses `TR` or `trace` without a value. For a yes/no check
send `boolean_value` alone, including `false` for a checked condition
that was absent. Omit unperformed checks.

For a pad check, use the same metric with positions `left_front`,
`right_front`, `left_rear` and `right_rear`. Set `point` to distinguish
inner and outer pads when measured separately. See **Record a measurement
set** in the [interactive reference](install.md#interactive-api-reference).
A reading can identify a [tire](#wheels-and-tires) by `tire_id` even while
it is in storage.

Link a set to a known `work_record_id`, `squawk_id`, `odometer_reading_id`
or `event_id` on the same vehicle. Links are optional and explicit.
An inspection after unloading can refer to a track day several days
earlier. See [events](#events-and-logbook).
A measurement does not close a squawk, release a restriction or grant
service credit.

GET `/vehicles/{id}/measurement-sets` for up to 50 sets per page in
`measurement_sets`. Follow `next_offset` as for [fuel fills](#vehicle-history-api).
GET `/measurement-sets/{id}` for the editable record. PUT the complete
set with the current `If-Match` and every existing reading ID exactly
once. Keep IDs with their readings when reordering. Omit the ID to add
a missed reading. The ETag covers all results. Only administrators can
[withdraw](#withdrawing-records) one reading or the entire set.

POST accepts up to 64 KiB. PUT accepts up to 128 KiB to make room for
reading IDs. A larger request returns 413. Before saving either request,
Shadetree checks that the individual GET response fits in 128 KiB. If it
would exceed that limit, the API returns 422 and saves nothing. Shorten
notes or split a large panel into smaller sets.

## Media and attachments

Members and administrators can upload a file once and attach it to each
record it supports. All three roles can retrieve an original by ID,
even before the first attachment. Administrators can find a lost ID with
`GET /api/v1/media`. The `media` array includes each active upload once,
newest first, with its ID, upload time (`added`) and `original` metadata.
It includes unattached files and omits file contents. Follow `next_offset`
as for vehicle history.

1. Send `POST /api/v1/media` with a fresh `Idempotency-Key` and a
   `multipart/form-data` body. Put the original bytes in the `file` part
   (up to 128 MiB). Optional text fields are `original_filename`,
   `content_type`, `source` and `source_reference`. Send each field once.
   The file part supplies the name and MIME type unless overridden.
   The default type is `application/octet-stream`. Allow up to 64 KiB of
   UTF-8 metadata and 128 MiB plus 128 KiB for the entire request.
2. Send `POST /api/v1/media-attachments` with another fresh key and a
   JSON object. Use the returned upload ID as `media_id` and supply
   exactly one target ID. For example, use this shape for a pump receipt.

   ```json
   {
     "media_id": "01947b6a-cb00-7000-8000-000000000005",
     "fuel_fill_id": "01947b6a-cb00-7000-8000-000000000003",
     "caption": "Pump receipt"
   }
   ```

   For other targets, use `registration_id`, `odometer_reading_id`, `vehicle_id`,
   `work_record_id`, `squawk_id`, `service_schedule_id`, `event_id`,
   `logbook_entry_id`, `expense_id`, `tire_id`, `tire_mounting_id`,
   `measurement_set_id` or `measurement_id`.
   Use the set ID for a shared report or the reading ID for a detail photo.
   Each link has its own optional caption. A second active link for
   the same pair returns 422.
3. Read `GET /api/v1/vehicles/{id}/media-attachments` for all attachments,
   newest link first. Each page contains up to 50 entries
   in `attachments` with the link ID, target, caption when set and
   original metadata. Use `next_offset` as in [vehicle history](#vehicle-history-api).
   Download the bytes with `GET /api/v1/media/{media_id}/content`. The
   server sends a binary attachment without reflecting the submitted name
   or MIME type in the headers.

### Authenticated previews

Each original has a browser page at `/app/media/{id}`. The metadata
response includes `X-Shadetree-Vehicle-ID` when the file appears in
exactly one vehicle's attachment history. Count distinct vehicles, including
retired ones, across direct links, linked records and tire installations.
The file page remembers that vehicle or the fleet if the header is absent.
It saves the selection before fetching the picker list so that settings
inherit it even if the lookup fails or navigation interrupts it. If both
active and retired lists omit the selected vehicle, use the fleet.
Links can change independently of the metadata ETag.
The handoff carries only archive identifiers, the checksum and URLs.
Submitted text never becomes part of the agent reference.

`X-Shadetree-Original-Format: pdf` on metadata identifies a PDF signature
in the original bytes, independent of names, MIME types and preview
availability. **Open PDF** fetches the original with the page's session,
checks the signature again and opens a temporary PDF blob URL in a new
tab. The file page keeps the URL available for reloads until the viewer
closes or the file page's session ends. Leaving the file page can also
release the URL. The content route still serves only binary attachments.

All three roles can request `GET /api/v1/media/{id}/thumbnail` (320 pixels)
and `GET /api/v1/media/{id}/preview` (2048 pixels by default). The size
limits the long edge of a JPEG with embedded metadata removed. PDF
thumbnails always show page one. A preview can select a one-based page
and request higher resolution, for example `?page=2&size=4096`. Omit
`page` for page one. Only PDFs support later pages and the larger size.

`X-Shadetree-Preview-Page` identifies the PDF page. Full previews also
carry `X-Shadetree-Preview-Pages` with the total. During upgrades an
older renderer can still provide page one without the count. The browser
labels this case and offers the full original. With a count, the reader
loads pages near the viewport and requests sharper pages as needed.
A small photo keeps its dimensions. Original downloads stay byte for byte.

- **204** means no preview is available, including disabled rendering,
  unsupported formats, unavailable pages or sizes and unreadable files.
- **404** means the original is absent or withdrawn.
- **503** indicates a temporary failure. A client can retry or download
  the original independently.

Authenticate and check the original's visibility even on a cache hit.
Cache successful JPEGs in the application by digest, page and size. Evict the
oldest entries at 512 items or 32 MiB of buffers. Restart Shadetree to
invalidate the cache after a renderer upgrade. Serialize misses before
loading the original. Recheck access and visibility after waiting or
rendering. Allow up to 20 seconds for the request's work, with separate
five-second database deadlines.

The [private renderer](install.md#photo-and-pdf-previews) receives only
original bytes, size and page. It checks signatures and uses `vipsheader`
to count PDF pages for full previews. The count and `vips thumbnail` share
a ten-second deadline. The renderer removes its temporary files and
accepts one job at a time. The archive checks the JPEG type, size and
dimensions before serving it. The app never sends
cookies or API credentials, follows redirects or uses an environment
proxy for rendering.

### Original transfers and corrections

Authenticated uploads and downloads each have five minutes to transfer
the original.

Retry a POST with the original account, key and input. Uploads compare
the metadata and a digest of the file bytes. A changed multipart boundary
doesn't affect the comparison. A new key creates an independent original,
even when the file is identical.

For corrections, read `GET /api/v1/media/{id}` or `GET /api/v1/media-attachments/{id}`
and PUT the complete editable fields to the same URL with the quoted
`ETag` in `If-Match`. Omit the computed `byte_size` and `sha256` from a
metadata edit. It affects every use of the file. A caption edit must keep
both IDs. Omit the caption to clear it. Original bytes cannot be replaced.

For a file attached to the wrong record, [withdraw the link](#withdrawing-records)
and create a new one on the correct record. If the file itself was uploaded
by mistake, withdraw the original to block downloads everywhere.

## Workshop design proposals

Preserve what the workshop knew at the time and make it easy to discover
what happened afterward. An invoice can tell you what a shop charged.
It rarely tells you why work stopped, where someone put the hardware or
which photo will help the next person do the job.

These are proposals to test after v0.2.0. The [roadmap](../README.md#roadmap)
sets the scope. The [operator guide](install.md#vehicle-history) describes
the current browser. Start on desktop. Give [phones](#mobile-capture-and-quick-lookups)
and tablets separate design passes.

### Desktop plan

1. **Check a paper receipt.** Start with a date, a total or both. Show
   results beside the selected record and its evidence. Try a stack of
   receipts from one car. Can someone tell which ones still need scanning
   without losing their place between lookups?
2. **Research a car.** Reuse the same record view for a targeted search
   and for browsing years of history. Find the last brake inspection,
   open its invoice, then return to the surrounding activity. Check that
   a long run of fillups neither buries the inspection nor hides a fuel
   receipt from search.
3. **Test a workshop handoff.** Have two people take turns on a sample
   job. Can the second person resume it from the last note, photos and
   outstanding work? Use what they missed to decide which facts need
   their own fields.

Use synthetic examples in the repository. For the first implementation,
follow one receipt from search to evidence and back. Check which questions
the existing API can answer across the whole history before changing it.
Leave automated intake, native clients and photo markup for later.

### From a receipt to the original

Checking a physical folio is an initial audit. Everyday use will more
often start with a question about the car. Both paths need to reach the
same records and evidence.

Keep the workshop header and vehicle picker. Show a breadcrumb trail near
the top, such as **Fleet › Vehicle › History › Visit**. Preserve the search,
filters, sort order and selected result on return. Let someone check the
next receipt without selecting the car again.

Search with whatever the paper supplies, such as a date, total, shop or
invoice number. Include individual fillups. Compare the record and the
scan before deciding what to do.

| What turned up | Next step |
| --- | --- |
| A matching record and its receipt | Verify the original and move on. |
| A record without its receipt | Find and link the scan, or scan the paper if needed. |
| A scan without the expected record | Check its other links before creating a record. |
| Several candidates or no clear match | Widen the search or set the receipt aside for review. |

Show what the search covered. A partial page, a failed read or a scan
outside the selected vehicle can all make a match easy to miss. Keep the
[administrator upload list](#media-and-attachments) separate from ordinary
searches of linked files.

### Reading the history

Keep current mileage, active squawks and restrictions visible on the
vehicle overview. Let a reader go from a count by year or record type to
the underlying activity. Group the timeline by day. A compact entry might
say **Work** with **Oil change** and **Brake inspection** taken from the
recorded services. Open the visit for the full title, notes, costs and
evidence. A title alone cannot establish service credit.

Try folding routine fillups between visits into a line such as **1,875 miles
travelled · 6 fillups**. Expand it in place to see every stop. Omit distance
when the readings or their order are uncertain. A page boundary must not
turn a partial count into a total. Keep individual rows available for
fuel research and [filing order](#vehicle-overview-and-activity) for audits.

Most readers will reach a file through a record. Reuse one layout for
related records and attachments on visits, fillups and other detail pages.
Show PDFs as documents with page previews and photos as a small gallery.
Keep downloads available without previews. From an original, link back to
each record that uses it and show the caption for that link. Move the full
**Original files** list off the overview into a separate page with search
and filters for date, source and file type. Include scans attached directly
to the vehicle even if they have no dated record.

### Picking up a job

Try a board with **Ready**, **In progress** and **Waiting**. A card should
show the latest update and explain any delay. If someone posts a photo
today, the next person should still see that the job has waited six days
for parts and who will check delivery. Silence alone says little about
progress. Missing dates on an imported visit do not establish that someone
plans to work on it.

Build the job history from dated notes and photos. Let each person
contribute without having to classify every observation first. Record what
came apart, where the fasteners went, what failed and what worked. Later,
turn a finding into a squawk or a follow-up job while keeping a link to
the original observation. Distinguish the job that uncovered a problem
from the one that addressed it. Surface notes and photos from similar
jobs, especially advice marked for next time.

An oil change can be finished while the car is still on the lift waiting
for diffuser spacers. Treat this as one open job with a completed service
in the prototype. A cracked speaker grille found during the same visit
can wait for a return trip. File a squawk or open another job to order the
grille. Both jobs might be waiting for parts, but only one prevents the
car from returning to service.

Today [service credit](#work-records) uses the completed visit's date and
odometer checkpoints. Recording the oil change and refit as two jobs is
an acceptable fallback. See how often this occurs before giving services
independent completion dates and readings. Keep [squawk closure and
release of a restriction](#squawks) explicit and independent of moving
a card or finishing work.

### Mobile capture and quick lookups

Design the phone as a workshop data logger. The working estimate is
95% capture and 5% lookup. Test that assumption in the garage.

- **At the pump**, photograph the display and receipt while logging a
  [fillup](install.md#logging-a-fillup). Can the driver put the phone away
  knowing which photos are saved and what still needs attention?
- **At the car**, let two people use their own phones on the same job.
  Take a photo, post a short update or check off an item as the work
  happens. Keep the vehicle and job in view. Preserve the author and
  distinguish the time of the observation from the time of filing.
  Let someone consult photos from the previous repair without losing
  a draft. Organize the evidence on desktop without reentering it.
- **Over dinner**, answer “When did I run the Dunlops on the 2006 Miata?”
  Show each [installation period](#read-tire-mileage-and-evidence) and
  link to the wheel changes. A purchase receipt or time on a rim in
  storage cannot establish when the tires were on the car.

### Later experiments

**Photo annotations.** Keep circles, arrows and numbered callouts separate
from the original. Let the same photo carry different markings in a job
note and a service guide. Selecting a number in the text should highlight
the region, and selecting the region should find the note. From a circle
around a rub mark, follow the original observation to the squawk, a photo
of the repair and a later inspection. Let the reader hide all markings.

**Scan intake.** A future connector could watch Paperless-ngx and propose
attaching a scan to an existing record or creating a new one. Show the
last successful check, what arrived, what matched, what failed and what
needs a decision. Let a person inspect the source and candidates together,
correct or defer a match and retry a failed delivery without duplicating
the original or the work. Keep the archive usable without the connector.

## Development and CI

`just ci` runs locally and in GitHub Actions. The gate checks formatting,
module consistency, lint, vet, race tests, coverage generation, known
vulnerabilities, pure Go builds for Linux amd64 and arm64, both amd64
images, native decoder tests and both Compose configurations. Run `just install-check` separately
to exercise a fresh install and restore. The Go version in `go.mod`
must match the pinned Docker builder. Lint and vulnerability tooling live in
separate modules under `tools/`.

The browser and renderer checks require a passing result from
`TestBrowserWorkflow` and `TestNativeRenderer`, respectively. A skipped
test or an empty selection fails the gate.

The same gate runs `just web-lint`, `just web-test` and `just browser-check`. Keep the
required GitHub check named **Go CI**. The [web tools](../tools/_web)
live outside Go package discovery because npm packages can include Go
files. ESLint checks browser and Node modules. Stylelint checks CSS syntax,
ID selectors, SVG styling, color literals and custom property references.

The [browser workflows](../scripts/browser) exercise the HTTPS handler
with synthetic records and a restricted database login. Each Go subtest
creates its own database, server, browser profile and passkey. Failure in
one area leaves the others free to run. Node tests cover formatting, vehicle
order, nearby stops and trip checks without a browser.
The workflows check keyboard and touch interaction, uncaught exceptions
and layout on both sides of the settings breakpoint. They run axe-core
on selected rendered states and report rule IDs and selectors. These automated checks cover a
subset of accessibility requirements. Phone emulation uses Chromium.
Check Safari and assistive technology separately.

Use focused branches and signed commits. Once `just ci` passes locally,
open PRs ready for review against `main`. Base dependent PRs on the
preceding branch. Keep the legacy application out of the build.
Consult its tests and parsers in Git history when checking assumptions.

## Release boundary

Only the maintainer publishes images. Both commands check that tracked
files are clean, `main` matches `origin/main` and the newest CI or weekly
run for that commit passed. Opening or updating a pull request runs CI.
Merging to `main` runs it again without publishing an image. Follow the
[release checklist](release-checklist.md) for preparation and verification.

- `just latest` dispatches [Latest](../.github/workflows/latest.yml) with
  the exact commit. The workflow checks the owner, revision and existing
  CI result before building `:sha-<full-commit-id>` and
  `:preview-sha-<full-commit-id>`. The command follows that run and
  reads the two digests from `image.txt` and `preview.txt`.
- `just release` reads `docs/releases/<tag>.md` from the candidate commit
  before it pushes a signed version tag. [Release](../.github/workflows/release.yml)
  checks the tag, runs CI again and reads the [same notes](../scripts/release-notes)
  from the tagged commit before building images. The GitHub release uses
  the heading as its title and the body as its introduction, followed by
  both image digests and GitHub's generated changes. The tag and assets
  are immutable. Keep editorial corrections in the repository.
  Only the newest release can move `:release`. Keep the tag ruleset,
  required Go CI check, signing keys and release immutability in place.
  `just verify-release` checks the tag against a trusted signing key.

Both workflows [build and attest](../.github/actions/publish-image/action.yml)
the amd64 archive and renderer images. Both images carry the same version
in their OCI metadata and the archive binary reports it too. Releases use
the signed tag. The Latest workflow checks out the full history and runs
the same [version script](../scripts/describe) as local builds.

Registry tags are separate from the version. Renderer tags carry a `preview-`
prefix, including `:preview-latest` and `:preview-release`. The two tags
move separately. Pin the digest pair to deploy an exact build.
The workflows serialize [promotion by digest](../scripts/promote-image).
Only a build still at the tip of `main` moves `:latest`. If `main` advances
while the build runs, the manual command fails and can be retried after
pulling. A formal release can still move `:release` in that case.
`just publish-check` tests these decisions offline as part of `just ci`.
See [operator guidance](install.md#choosing-an-image) before redeploying.
