# Running Shadetree

The image runs `start` to apply pending migrations and serve the archive.
The default listener is loopback. Browser access is off until you set a
stable HTTPS origin. Use `version` to inspect a build without opening a database.

- **New workshop.** [Start the archive](#fresh-compose-install),
  [configure HTTPS](#https-reverse-proxy), [enroll a passkey](#browser-sign-in) and
  [create a vehicle](#first-vehicle).
- **Existing workshop.** [Choose an image](#choosing-an-image) and
  [review the migrations](#upgrading-a-rewrite-database). For all v0.0.x
  builds, [keep the legacy installation separate](#existing-installations).
- **Using the web UI.** Start with the [dashboard](#workshop-dashboard),
  [vehicle history](#vehicle-history), [vehicle editor](#editing-a-vehicle), [files](#original-files)
  or [fillups](#logging-a-fillup).
- **API clients.** [Set up the API](#local-fleet-api) or open the
  [interactive reference](#interactive-api-reference).
- **Troubleshooting.** [Find a request in the logs](#request-failures)
  or [restore a backup](#backup-and-restore).

## Existing installations

For v0.1.0 and later, [check the upgrade steps](#upgrading-a-rewrite-database).
All v0.0.x builds use the legacy database and file store. The last published
legacy release was v0.0.8. The v0.0.9 source tag also uses the old schema.

Use the instructions and stack from the version you run, such as the
[v0.0.8 installation guide](https://github.com/nugget/shadetree/blob/v0.0.8/docs/install.md).
Keep the legacy database and its file volume together. A database dump
alone cannot recover the old application's attachments.

The [legacy stack](../deploy/compose.yaml) and `just backup-check FILE`
support releases through v0.0.8. Use the
[rewrite stack](../deploy/compose.rewrite.yaml) for new installations.

Check both the Compose file and the image before updating a Git stack.
Pin legacy images by digest. The moving `:release` tag now selects the rewrite.
To identify a published image, `just verify-release vX.Y.Z` checks the tag
against your trusted signing keys, the immutable release and the image
attestation, then prints the digest reference.

The rewrite needs a fresh database. Keep any transfer of historical data
separate from schema installation. Verify a restore of both sources before
retiring either copy.

## Choosing an image

For an archive on the current schema, choose how to follow
`ghcr.io/nugget/shadetree` when you pull and recreate the container.

- `:release` follows the newest formal release. To pin a verified release,
  use the digest from `just verify-release vX.Y.Z`.
- `:latest` follows builds the maintainer explicitly publishes from
  `main`, including changes between releases. This is also the tag Docker
  uses if you omit the tag.
- `:sha-<full-commit-id>` identifies a build published by `just latest`.
  Rebuilding the same commit can change its digest. Save the printed
  `ghcr.io/nugget/shadetree@sha256:…` reference to pin the exact image.

Publishing an image leaves running containers alone. The
[development stack](../deploy/compose.rewrite.yaml) uses
`SHADETREE_REWRITE_IMAGE` for the archive and expects local images.
Pull a published image before recreating the service or change the
pull policy in your own stack. Match the [renderer](#photo-and-pdf-previews)
to the archive version if you use previews. Keep the legacy stack's
`SHADETREE_IMAGE` pinned to its legacy digest.

Members and administrators can
check the revision under **About Shadetree** at the bottom of the profile
menu. You can also read the `starting` event at the top of the container
log or run `/shadetree version` inside the new container.

An exact release tag appears as `v1.2.3`. Between releases, a version
such as `v1.2.3-4-g0123456` means Git counts four commits since `v1.2.3`
and the built commit starts with `0123456`. The branch and revision
appear separately. Local changes add `-dirty` to the version.
**Release notes for v1.2.3** opens that release on GitHub. For a later
or modified build, **Closest release to this build** means the notes
cover only the tagged version. Choose **Commit** for the exact source
revision. Builds without a known release tag omit the release link.

Back up before upgrading. Either channel can [apply migrations at
startup](#upgrading-a-rewrite-database). An older image can refuse a
newer schema, so returning to `:release` may require restoring a backup.

## Photo and PDF previews

Previews are optional. The [development stack](../deploy/compose.rewrite.yaml)
enables them. Other installations can upgrade Shadetree alone and keep
using file pages, downloads and **Copy for agent**. Existing originals
render on demand. No migration, reimport or extra backup is needed.

For a private Compose deployment, follow these steps.

1. Copy the `preview` service and the internal `previews` network from
   the development stack. Remove `pull_policy: never` and replace
   `shadetree-preview:dev` with `ghcr.io/nugget/shadetree:preview-latest`
   for `:latest` or `:preview-release` for `:release`. For a pinned formal
   release use `just verify-release vX.Y.Z preview`. The v0.2.0 images
   require Linux amd64. The v0.2.1 archive and renderer support Linux
   amd64 and arm64. Remove any `platform: linux/amd64` override on both
   services to run natively on arm64.
2. Connect Shadetree to `previews` in addition to its existing networks.
   Set `SHADETREE_PREVIEW_URL=http://preview:8081` on **Shadetree**. Use
   an HTTP or HTTPS origin with an explicit port and no trailing slash.
   Set `SHADETREE_PREVIEW_LISTEN=0.0.0.0:8081` only on the isolated
   renderer. Its default is `127.0.0.1:8081`.
3. Keep the renderer off the proxy and database networks. Never publish
   its port. It accepts unauthenticated internal requests containing whole
   originals. Give it no credentials, persistent volumes or host mounts.
   Retain the read-only filesystem, dropped capabilities, 256 MiB temporary
   filesystem, 128-process limit, two CPUs and 1 GiB memory limit.
4. Recreate both containers. On a vehicle, choose **Files** and open a
   known photo and PDF.
   Check the thumbnail, turn to page two of a multi-page PDF, zoom in
   and try **Open PDF**. Check **Download original** separately.
   If the renderer stops, uncached requests can fail while the archive
   stays available. Check the renderer logs and container memory limit.
   Remove `SHADETREE_PREVIEW_URL` and restart Shadetree to disable previews.

Upgrade the pair together. The renderer image carries libvips, HEIF and
PDF decoders and fonts. Rebuild it for Alpine security updates and run
`just preview-check` after decoder changes. Restarting Shadetree removes
its in-memory preview cache. Restore only the archive database.

## Fresh Compose install

This starts a persistent archive from source. Use Git,
[just](https://just.systems/), OpenSSL and Docker with Compose and Buildx.
To check the installation without keeping any data,
[rehearse installation and restore](#rehearse-installation-and-restore) instead.

Use the [rewrite stack](../deploy/compose.rewrite.yaml) on a local Docker Engine
28 or newer with current Compose and [both build platforms](#development).
Choose an unused project name. Keep it and both passwords for subsequent starts. Generate
the passwords once in a private terminal and store them outside Git.
Use hexadecimal values so the application password is safe in a URL.

```sh
git clone https://github.com/nugget/shadetree.git
cd shadetree
just image
export POSTGRES_PASSWORD="$(openssl rand -hex 32)"
export SHADETREE_DB_PASSWORD="$(openssl rand -hex 32)"
archive() { docker compose -p garage-dev -f deploy/compose.rewrite.yaml "$@"; }
archive up -d --wait
archive exec -T shadetree /shadetree user add editor --admin
```

The API is now available on `127.0.0.1:8080`. Keep this shell open for
the `archive` commands below. For the web UI, [configure the proxy](#https-reverse-proxy)
and [invite the administrator](#browser-sign-in). For API-only use,
[issue a token and create the first vehicle](#first-vehicle).

Set `SHADETREE_HTTP_PORT` to change the host port.
The PostgreSQL port stays unpublished. `archive down` keeps the volume.
Reusing a volume skips initialization, even if you rename the database.
Changing the Compose passwords cannot reset an existing login.

### Backup and restore

To test recovery, save a private custom dump and use a different, unused
project. Start only PostgreSQL there so the init script creates the roles
and empty database before the application can migrate it. These commands
use the same passwords for convenience. You can set new ones for the
second project. Give it a different host port if the first is still up.

```sh
restore() { SHADETREE_HTTP_PORT=8081 docker compose -p garage-restore -f deploy/compose.rewrite.yaml "$@"; }
backup=$(mktemp -d) &&
archive exec -T postgres pg_dump -U postgres -Fc shadetree > "$backup/archive.dump" &&
  restore up -d --wait postgres &&
  restore exec -T postgres pg_restore -U postgres --exit-on-error \
    --single-transaction -d shadetree < "$backup/archive.dump" &&
  restore up -d --wait
```

Verify the restored records and credentials. A restore can bring back
revoked tokens, passkeys, sessions and unused enrollment links, including
links consumed after the dump. Keep the restored archive private until
you reconcile access. The development stack has no scheduled backup.

## HTTPS reverse proxy

Shadetree speaks plain HTTP. Keep the default `127.0.0.1:8080` for a
local process. A proxy on the same host can forward HTTPS requests to the
rewrite stack's loopback port. For a proxy in another container, remove
the app's `ports` mapping and connect the proxy and app to a shared Docker
network. Keep PostgreSQL on a separate internal network. Set
`SHADETREE_LISTEN=0.0.0.0:8080` inside the app for IPv4, or `[::]:8080` for
IPv6. These binds accept traffic on every interface in that family.
Never publish the plain HTTP port to the internet.

Forward `/api/v1/` on the HTTPS hostname. For browser access, also forward
the **exact path** `/` and the prefix `/app/` to Shadetree without rewriting
the paths. This applies to upgrades from an API-only proxy rule, including
installations that already use passkeys. The root serves both sign-in and
the dashboard. The other screens, scripts and styles use `/app/`.
Keep `/healthz` local. Preserve the public `Host`
including any nondefault port, `Origin`, `Sec-Fetch-Site` and authentication
headers. Keep `Authorization`, `Cookie`, `Set-Cookie`, `X-Shadetree-Provision`,
query strings, request bodies and enrollment responses out of proxy logs.
To accept a 128 MiB original, allow a multipart body of 128 MiB plus
128 KiB at the proxy. Allow five minutes for an upload or download
and additional time for the database work. Shadetree checks access
before reading an upload. It allows five seconds to recheck access and
save the file, or five seconds to fetch an original before a download.
Ordinary JSON requests retain the five-second deadline.

Shadetree buffers the entire original in memory. Allow room for the file
and additional copies made while reading the request or communicating
with PostgreSQL. Concurrent transfers multiply that memory use. Each full
database backup includes the originals.

By default, fleet clients need the HTTPS URL and a browser session or a token. They need no private
network access. The API ignores forwarded identity headers. The local
`/shadetree health` command probes `GET /healthz` over loopback. It succeeds
only when the running server can reach PostgreSQL.

## Guest access

**Anyone who can connect to this Shadetree server can read the entire fleet
when guest access is enabled.** This includes API clients, even if you
haven’t enabled the browser interface. Guests can see current restrictions,
activity, VINs, locations, costs and technician names (including usernames
when no display name exists). They can download original files with embedded
metadata. Anyone with a file ID can retrieve the original even before
you attach it to a record. There is no per-vehicle filtering or redaction.
Review existing records and agree on what people can upload before
enabling access.

Guests can choose **Sign in** to make changes. Signing out returns to the
guest view. Account settings, profile pictures, private installation settings
and administrative operations still require authentication.

Access is off by default. To enable it on a migrated installation, run the
following commands with the [Compose helper](#fresh-compose-install).

```sh
archive exec -T shadetree /shadetree guest enable --acknowledge-unrestricted-reads
export SHADETREE_GUEST_ACCESS=enabled
archive up -d --wait
```

For other deployments run the same CLI command against the intended database
and set `SHADETREE_GUEST_ACCESS=enabled` on the server process. Keep the
setting in your deployment configuration across restarts. Both `start` and
`serve` refuse to listen if the setting is enabled without database consent.
An unset, empty or `disabled` setting keeps the fleet private. Other values
are invalid. Verify that a fresh browser shows the guest notice and
`GET /api/v1/vehicles` without credentials returns 200.

To stop new guest reads immediately and keep the next startup private, run

```sh
archive exec -T shadetree /shadetree guest disable
unset SHADETREE_GUEST_ACCESS
archive up -d --wait
```

Verify that the same request returns 401. Revocation cannot recall downloads,
open pages or transfers already authorized. Database backups include consent.
Keep guest access disabled when restoring until you verify the data and
intended audience. The application has only SELECT on the consent table
during ordinary requests. The CLI needs permission to assume the database
owner role. Protect the database credentials accordingly.

## Request failures

For a 500 or 503, copy the `X-Request-ID` response header from the
browser's Network panel or your API client. Search Shadetree's JSON logs
on stderr for that `request_id`. With the [local Compose setup](#fresh-compose-install),
use `archive logs --no-log-prefix shadetree | grep -F 'JMIBNWL5KK24EUFQY3ZLQXK7NM'`
with your ID. Each attempt gets a fresh ID. A proxy that rejects the
request before Shadetree handles it has no Shadetree ID to return.

The default `SHADETREE_LOG_LEVEL=info` includes startup, shutdown, warnings
and errors. For a short investigation, set `SHADETREE_LOG_LEVEL=debug`
on the archive server and restart it. With the local stack, run
`SHADETREE_LOG_LEVEL=debug archive up -d shadetree`. Debug adds the status
and elapsed time of completed requests except health checks. An
`upload received` event gives the time spent reading the original in
`body_read_ms`. Run `SHADETREE_LOG_LEVEL=info archive up -d shadetree`
afterward to limit log volume.
Other levels prevent startup.

For a `database request failed` event, check these fields together.

- `route` is a registered pattern. `operation=authenticate` means the
  initial access check failed. `recheck_access` means the second check
  failed after an upload or preview.
- `cause` distinguishes an expired deadline (`deadline_exceeded`) from
  connection and network failures or a PostgreSQL error (`postgres`).
  Check `sqlstate` when present. A 503 alone cannot identify the cause.
- `elapsed_ms` measures time since dispatch. Compare `budget_elapsed_ms`
  with `budget_ms` for the current operation. The upload's five-second
  write budget starts after the body arrives and includes the access recheck.
- For a transaction failure, `stage` and `stage_elapsed_ms` identify where
  it failed and how long that step took. For example, `claim` reserves the
  retry key, `insert` creates the record and `commit` finishes the transaction.

Shutdown can interrupt database work or preview rendering. Look for
`cause=server_shutdown` and status 503. A client disconnect generates
no database error report.

After an interrupted edit, read the record again before retrying. The
database may have committed the change before the response was interrupted.
For a retryable creation, repeat the original request with the same
`Idempotency-Key`.

For an `HTTP handler panic` entry, check `route`, `status`,
`response_started` and `stack`. The stack lists functions and source
locations. The server omits arguments and the panic value. If the response
had already started, the status is the one sent before the failure.
Discard any partial download and fetch the original again.

## Workshop identity

Set the workshop name before issuing passkey invitations so the provider
receives it during registration. A rename preserves existing passkeys.
The sign-in page uses the new name on its next load. A passkey provider
can keep its original label.

**The full and abbreviated names, accent color and workshop images
are public**, even when browser access is off. Leave them unset to use
Shadetree and its bundled icon. Any signed-in account can read the
workshop's contact information. Only administrators can edit settings
and publish images.

In the [dashboard](#workshop-dashboard), open the profile menu and choose
**Site settings**. Use **Workshop identity** for names, color and images,
**Address and contact** for workshop details and **Defaults** for the time
zone and registration warning. Enter an IANA name such as `America/Chicago`
to change fleet status and deadlines at local midnight. Leave it blank
for UTC. Save each section before leaving it. Clear a field to remove
its saved value.

Under **Public images**, choose an image or drop it on the desired row.
The workshop logo keeps its proportions. Other slots use square crops.
Choose **Use image** to preview the result, then **Publish** to make it
public. Publish each image separately. **Discard** cancels a preview.
**Reset** restores an inherited image.

To try a workshop accent, select the swatch or type a hex color such as
`#1f4a38`. **Save settings** previews the color with contrasting text.
Select **Discard changes** to cancel your edits. Clear the accent and
save to restore the default. In light and dark mode, the accent marks
primary actions and frames the selected lamp. The symbol inside the
frame keeps its warning color.

To change settings through the API, use the following steps.

1. Open the [API reference](#interactive-api-reference) and enter an
   administrator token. Under **Workshop identity**, run **Read workshop
   settings** and copy the quoted `ETag` response header.
2. Run **Edit workshop settings** with that value in `If-Match`. Send only
   the fields you want to change. Use `null` to clear a saved value.
   A 412 means someone else edited the settings. Read them again before
   applying your changes.
3. Check **Read the public workshop identity** without a token. Check
   `/api/v1/auth/` too if you enabled browser sign-in.

This example supplies contact details for receipts. The website can use
a different hostname from the sign-in page. It never changes the login
origin. The [client defaults](design.md#workshop-identity) are optional.

```json
{
  "name": "Orchard Motor Works",
  "short_name": "OMW",
  "accent_color": "#1f4a38",
  "address_line_1": "10 Example Street",
  "address_line_2": "Suite 2",
  "city": "Sample City",
  "region": "MA",
  "postal_code": "01234",
  "country": "US",
  "phone": "+1 555 0100",
  "email": "service@example.test",
  "url": "https://workshop.example.test",
  "time_zone": "America/New_York",
  "registration_warning_days": 30
}
```

Start with one square `logomark`. It supplies all four images until you
override a slot. Use `logo` for a wide header or receipt logo, `favicon`
for the browser tab, and `app-icon` for a home screen. Read the target image
and copy **its** quoted ETag. Use **Publish a workshop image** to PUT the
PNG with `Content-Type: image/png` and `If-Match`. Use **Restore an inherited
workshop image** to remove an override. Supply a square PNG except for
the logo. Each side can be up to 2048 pixels. Both the uploaded file and
the re-encoded image must fit in 2 MiB. The archive backup includes the
settings and published images. Keep your source art separately.

### Managing users

Create the first administrator with `user add NAME --admin`. Give that
administrator a [passkey invitation](#browser-sign-in) or issue a bearer
token for an API client. After that, routine account management needs no
shell or database access.

Open the profile menu and choose **Site settings → Accounts**.
Choose **New account**, enter a username and select a role. After
creation, the account opens so you can add a picture and choose
**Issue invitation**. Copy the link before closing the dialog.

Search by username or display name and choose **Manage** to edit an account.

- Under **Account details**, edit the username, display name or role and
  choose **Save changes**. Changing a username or role cancels pending links.
  Another administrator must change your own role.
- Under **Profile picture**, choose or drop a photo, adjust the crop and
  choose **Save picture**. Anyone signed in can see it. **Remove picture**
  restores the initial. Both actions take effect immediately and leave
  unsaved account details in the form.
- Under **Sign-in access**, issue, replace or cancel a link, disable access
  or restore an account. Disabling someone preserves their work history and
  hides their picture. It revokes sessions, tokens and pending links.
  Restoring access shows the picture again and allows fresh sign-ins with
  retained passkeys.

If the account list fails to refresh after a change, choose **Retry**
beside the list. This reads the latest accounts without repeating the
change. To automate account management, use the [admin API](design.md#user-administration).

1. POST `/api/v1/admin/users` with a new UUID in `Idempotency-Key` and a
   profile such as `{"username":"alex","display_name":"Alex","role":"member"}`.
   Choose `viewer`, `member` or `admin` explicitly.
2. GET the returned `Location`. Use its quoted ETag as `If-Match` when
   updating the account or issuing a link. Refetch after each change.
3. POST `/api/v1/admin/users/{id}/invite` with no body to enroll a first
   passkey. Set `SHADETREE_WEB_ORIGIN` before issuing links. Deliver the
   returned URL privately. If you lose it, read the user again and issue
   a replacement. To cancel, DELETE `/api/v1/admin/users/{id}/links/{link_id}`
   using the ID from `pending_link`.

DELETE on the account disables access and revokes its tokens, sessions and
links. The username stays reserved and work history keeps its attribution.
POST `/api/v1/admin/users/{id}/enable` to allow fresh sign-ins with retained
passkeys. Previously revoked tokens, links and sessions stay revoked.
Only the CLI issues bearer tokens.

## Browser sign-in

Browser access is off by default. Choose a stable, dedicated HTTPS hostname
before enrolling anyone. Passkeys are bound to that hostname. Changing it
requires recovery on the new host. Set `SHADETREE_WEB_ORIGIN` to the exact
lowercase HTTPS origin without a path or trailing slash. Include a port
only if it differs from 443. Use the same value for the server and the
CLI that issues links. A nonempty invalid value stops startup.

After configuring the [reverse proxy](#https-reverse-proxy), use the
[Compose setup](#fresh-compose-install) and an existing enabled account.

```sh
export SHADETREE_WEB_ORIGIN=https://garage.example
archive up -d --wait
archive exec -T shadetree /shadetree passkey invite editor
```

Both the command and the API return `id`, `url` and `expires` once. Deliver the complete URL
privately to the intended person. Anyone with the link can enroll a passkey.
The secret follows `#` and the sign-in page clears it from browser history.
Keep it out of logs and the API explorer. Each link lasts 24 hours, works
once and supersedes any previous link for the account. Cancel an outstanding
link with `archive exec -T shadetree /shadetree passkey revoke-link ID`.

Open the link in a current browser, choose **Create passkey** and follow
the passkey provider's prompts. Registration opens the dashboard.
For later sign-ins, open the workshop address, such as
`https://garage.example/`, and choose **Sign in with a passkey**.
A passkey synced through a provider such as 1Password can sign in on a new
browser without an invitation. **Keep me signed in on this browser** applies
to the browser you are opening, even if you approve the sign-in on a phone.

| Browser choice | Idle limit | Maximum lifetime | Cookie |
| --- | --- | --- | --- |
| Shared (default) | 15 minutes | 12 hours | Browser session |
| Personal (opt in) | 30 days | 90 days | Persistent |

Choose **Sign out** in the profile menu before handing over a shared computer.
Browser session restoration can retain cookies. If another tab changed
the session, check which account is active before signing out again.
Signing out revokes the session on the server. The next sign-in replaces
the unusable cookie.

Open **Personal settings → Sign-in and security** in the profile menu
to see signed-in browsers and passkeys. The page lists this browser first.
Rename it to help identify it from another browser, where you can sign it
out. The name lasts until this sign-in ends. If Shadetree cannot confirm
a sign-out, the error stays with that browser while you manage others.
Passkey names stay with your account across sign-ins. Renaming one leaves
the name in your passkey provider unchanged. See the
[browser API](design.md#browser-authentication) for passkey revocation.

Use a single server process. Restarting interrupts
unfinished sign-ins. Established sessions survive a restart.

For a lost passkey, first verify the person's identity. Sign in as a
different administrator with a passkey. Within five minutes choose
**Site settings → Accounts → Manage → Issue recovery link** or POST
`/api/v1/admin/users/{id}/recover` with the user's current `If-Match`
and no body. Use the same browser session within five minutes of verification.
A bearer token cannot issue a recovery link. If no other administrator can
sign in, use `archive exec -T shadetree /shadetree passkey recover editor`.
The account must already have a passkey. Old keys and sessions keep working until
registration succeeds. Success revokes all previous passkeys and sessions
and signs in the new browser. Bearer tokens are separate. Revoke any
affected token with `token revoke ID`.

### First vehicle

An empty fleet is expected on first sign-in. Use the interactive API
reference once to create the first vehicle. It runs against this archive.
A passkey sign-in to the dashboard does not authenticate the explorer.

1. With the [Compose setup](#fresh-compose-install), run
   `archive exec -T shadetree /shadetree token issue editor setup`.
   Keep the returned `id` for revocation. Keep the `token` private.
   The example uses the first administrator, so this token can also
   manage accounts. A member token is sufficient if you have one.
2. Open `/api/v1/docs/` on your workshop's HTTPS host or
   [the loopback explorer](http://127.0.0.1:8080/api/v1/docs/).
   Paste only the token under **Authentication**.
3. Choose **Create a vehicle** and **Test Request**. Set
   `Idempotency-Key` to a fresh UUID, for example from `uuidgen`.
   Replace the entire example body with your vehicle's display name,
   such as `{"display_name":"Workshop van"}`. Send the request.
4. Look for HTTP 201 and the new vehicle ID. If the result is uncertain,
   retry the same body with the same key. Give each new vehicle its own key.
5. Reload the explorer to clear the token. Revoke the temporary setup
   token with `archive exec -T shadetree /shadetree token revoke ID`,
   replacing `ID` with the token ID from step 1. Open or reload the
   [dashboard](#workshop-dashboard) and select the vehicle.

The vehicle and its first set save together. With just a display name,
the set is called **Road wheels**. You can supply the name, description
and positions in [the creation request](design.md#vehicle-and-odometer-records)
or [set up the wheels](#managing-wheel-sets) later. No tires or
installation dates are assumed.

### Workshop dashboard

Open the workshop's HTTPS address at `/` with JavaScript enabled.
Select the thumbnail, name or arrow in the upper left to switch vehicles.
The vehicle name in the instrument panel opens that vehicle's overview.
The workshop mark in the picker represents **All vehicles**. The centered
workshop name opens the fleet and uses the short name on narrow screens.
The picker follows your saved order. Use **Retired vehicles** on the fleet
page to view earlier history.

Members and administrators can use three actions in the header. On narrow
screens they appear in a second row. From the fleet or settings, choose a
vehicle and select **Continue**. Check any suggested vehicle first.

- **Photo** opens the camera or file picker. On a job, the photo goes
  into the update under **Activity**. On an open fillup, it joins the
  draft. Elsewhere, it goes into the vehicle's [file form](#original-files).
  Review the selection before saving.
- **Measure** records a spot check on the vehicle. Open a job first
  to keep the [readings](#vehicle-history) with that job.
- **Fillup** opens [fuel entry](#logging-a-fillup) for the vehicle,
  even from a job. It opens a new tab if you have staged photos or a save
  awaiting confirmation. On an open fillup it returns to the current form.
  Choose **Close** or use the return link after saving to go back to the
  page where you opened or resumed the fillup. The selected lamp and
  timeline filters stay in place. A direct link returns to the vehicle
  overview.

Use the button with two rectangles in the header to show or hide labels
on these actions, the document and logbook controls, the instrument
lamps and **Look ahead**. Phones start with icons only. Your choice applies at every screen size and across tabs
and accounts using this workshop in the same browser profile.

In the vehicle picker, tap a row to open it or drag down from the
switcher and release on a row.
Release outside the list to cancel. If a vehicle has a display color, the
sliders button beside **All vehicles** opens the tint controls. Choose
**On hover** or **All rows**, adjust **Tint**, then use the same button to
hide the controls. Keyboard focus also previews the row color.

The picker starts at 44% on hover when the primary input supports hover.
Otherwise it starts at 100% on all rows. The browser remembers the mode
and a separate percentage for each mode. These choices apply to everyone
using this workshop in the same browser profile. Clearing site data
resets them. If the browser blocks storage, changes last for this page.

Select your picture or initial in the upper right to open the profile menu.
Open **Personal settings** and select your name to change your
[profile picture](design.md#profile-pictures). Choose or drop a photo,
adjust the crop, then select **Save picture**. Anyone
signed in to the workshop can see it. **Remove picture** restores your
initial. Under **Appearance**, choose **Light**, **Dark** or **System**.
**System** follows each device. The vehicle banner, lamps and **Look ahead**
controls follow the same choice. The vehicle color tints the banner and
leaves the warning colors alone.

The same editor prepares profile pictures, workshop images and vehicle
thumbnails. Use an image your browser can open, such as a JPEG or PNG.
Tap to center a subject, drag the image or use the arrow keys. Adjust
**Zoom** for a closer crop. **Reset** in the editor centers the image and
restores the initial zoom. The browser converts the crop to PNG locally.
If a phone photo won't open, export a JPEG and choose that copy.

Under **Personal settings → Date and time**, choose a date format by
example and a **12-hour** or **24-hour** clock. Each choice saves to
your account and updates the example. Choose **System** for either
setting to follow each device. Observations keep their original local
date and time. Filing times use your browser’s time zone. The browser
controls the appearance of date and time fields while you edit.

Under **Personal settings → Units**, choose **mi** or **km** for vehicles
without a configured odometer unit. **Automatic** uses the latest clear
odometer reading on those vehicles. If there’s no reading, choose a unit
when you enter a distance. Switching units leaves the number you typed
unchanged. Your preference follows your account across devices.

**Vehicle order** controls both the picker and the fleet. Choose
**Alphabetical**, **Recent** or **Custom**. The mode and custom order
follow your account. **Recent** uses the vehicles you opened in this
browser, including selections made in other modes.

In **Custom**, drag a handle or tap it to choose a numbered position.
With the handle focused, use the up and down arrow keys or Home and End.
Changes save immediately. Use **Undo** before leaving the page to reverse
a change. Switching modes keeps your custom order. Retired vehicles keep
their places when they return to service.

Administrators also see **Site settings**.
On phones, choose a section from the list and use the settings link above it
to return to the list. The header keeps your vehicle or fleet selected.
Open the picker to return to that selection or switch to another vehicle.
The engine outline reserves space for notifications. It has no live status.

If you open a bookmark while signed out, sign in to continue to that page.
If a session expires or changes in another tab, choose **Check sign-in**
and review the saved records before retrying. When you return to an open
tab without a connection, the page keeps your place. It checks your
account again when the browser reconnects. A change in permissions or
an ended session still requires you to check sign-in.

### Vehicle history

Select a vehicle to see open work, active squawks and recent history.
The banner shows the garage name, the latest unambiguous odometer
reading (**ODO**), when it was recorded and the distance since acquisition
when known. On a small screen the model description drops details such
as the generation and trim to fit. Tap **Details** for the full
specifications, identifiers, notes and the wheels
and tires currently fitted. Use the copy icon beside the VIN, plate or a
serial number to paste it into a parts search. If the browser blocks
clipboard access, copy the selected text manually.

The vehicle panel has eight links above the service and equipment
lamps. On a phone the links wrap into two rows of four. **Work** and
**Squawks** stay at the top right. You can switch directly between
**Fuel**, **Timeline** and the other vehicle views from this panel.

Choose **Measure** on the vehicle for a spot check or on a
work record to keep the results with that job. Both save to the vehicle’s history.
**Measure** shows the date and time you opened it, using your device's
time zone. For a reading you just took, leave it as shown.

Tap the pencil beside the time to make a change. Choose **Date only**
if you don't know the time. Changing the day clears the clock. You can
then choose **Use date** or enter a time and choose **Apply**. For a
reading taken elsewhere, choose **Other UTC offset…** from the time
zone menu. **Use now** updates the date and time to the present.

- **Odometer** records miles or kilometers. Choose **Read directly** for
  the dashboard or **From another source** for a reading from a report.
  On a job, tap **Odometer in** or **Odometer out** in the header to
  record a reading. Tap a saved value to correct it everywhere it’s used.
  Use the [API](design.md#work-records) to link a different reading or
  change the date of a reading with an exact time.
- **Diesel exhaust fluid (DEF)** records a dashboard warning. Choose
  **Distance to empty** or **Distance to restriction** to match the
  message. Enter the range and the **Odometer** shown at the same time.
  Choose **mi** or **km** separately for each. The estimated limit
  appears in the odometer’s unit. You can add a dashboard photo.
  On a job the odometer stays with the measurement and leaves both job
  checkpoints alone.
- **Brake pad thickness** requires all four wheels. Tap a gauge size
  in millimeters to fill the highlighted position and advance to the
  next empty one. The colors match the Lisle 81850 blades. You can
  also type a value in any position. Use **Measuring point** for inner
  or outer pads and save a separate set for each point.
- **Tire pressure** shows the [recommended cold pressures](#editing-a-vehicle)
  above the readings. Choose **psi**, **bar** or **kPa** to match
  your gauge. If the label uses another unit, **≈** marks the conversion
  and the original value appears below it. Enter a pressure for each tire.
  The pencil opens the vehicle editor in a new tab so you can add or
  correct the recommendation without losing the check.
- **Tire durometer** records hardness on the Shore A scale.
- **Tire tread depth** accepts millimeters or 32nds of an inch. For
  7/32 inch, select **32nds** and enter **7**. Use **Measuring point**
  to distinguish the inner, center and outer grooves in separate checks.
- **Brake fluid moisture** records water content as a percentage.
  **Brake fluid copper** records copper in parts per million. Choose
  **Less than** or **More than** if the tester shows a limit.
- Choose another measurement type or **New measurement type…** for a
  number with a unit or a yes/no check. A new type becomes available
  across the workshop. A job’s results appear in **Measurements** and
  **Activity**. Recording a measurement gives no service credit.

All three tire checks start with the positions recorded in **Wheels**.
Check the layout before entering readings, especially for an earlier
date. Choose **Motorcycle**, **Car** or **Dually** to change the layout
for this check. A dually has left and right readings for the front,
inner rear and outer rear tires. For hardness and depth, leave unchecked
positions blank or choose **Single reading** to omit the position.

To fix a mistake, expand a measurement in recent activity, the vehicle
timeline or a job’s **Measurements** or **Activity** section. Choose
**Correct measurement**, change the reading, date, time or notes, then
choose **Save correction**. A tire check shows just the positions you
recorded, even if the wheels have changed. Photos stay attached. A
linked odometer reading keeps its own mileage and time. If someone else
saved a change first, reopen the measurement to review their changes.

Use the [measurement API](design.md#measurement-records) to add a missed
reading, change a position, type or link, or record an oil analysis panel.
Lab results and trace findings stay visible when you correct the other
readings in a set.

If a save is interrupted, reopen **Measure** on the same page
and choose **Retry measurement**. Discarding a retry leaves any saved
reading, uploaded original or new measurement type in the archive.

Select any lamp, even a dark one, for its own page. Choose another lamp to
switch topics. Select the garage name in the vehicle banner to return
to the overview. You can bookmark any lamp or use the browser's Back
button. Each page has a path under `/app/vehicle/{id}/`, such as `fuel`,
`work` or `oil`. Custom lamps use the service name, such as
`spark_plug_replacement`. Shadetree numbers matching names. Check your
bookmarks after renaming a service or changing which lamps share a name.

- **Work** shows recent work. **Open work records** appears when there
  are records to pick up. To start a new one, choose **Add work record**
  and describe the service or symptom. Check the start date and who is
  doing the work. The defaults are the current workshop day and **In-house**.
- **Squawks** shows active reports and their history. Selecting the lamp
  opens a single active report automatically. A closed report can still
  restrict or ground the vehicle until someone releases the hold.
- **Wheels** opens **Wheels and Tires** at `/wheels`. Check the installed
  set, its installation date and tire mileage by axle. Compare the
  sets in one table. Wheel changes and related services follow the table.
  Members and administrators can [manage wheel sets](#managing-wheel-sets).
- **DEF** appears after the first report. Open it to see the original
  range, estimated limit, photos and earlier reports. Choose **Record DEF**
  for an updated reading. **Refill confirmed** or **Warning cleared**
  turns off the lamp and keeps its history.
- Service lamps show the schedule and deadlines. **Related services**
  lists completed work with the same symbol, even without a schedule.
  Select a completion to open the visit. Bars compare days between
  consecutive visits for the same service. Distance appears when the
  checkpoints are comparable.

When a service is due or overdue, members and administrators can also
choose **Add work record** directly on its lamp. For example, **Oil**
fills in the names of the oil services due now. Edit the description and
check only services you’ve already performed. Choose **Create work record**.
For work still to come, add the services under **Work record** when you
finish. Creating the record leaves reminders and driving restrictions alone.
During a projection, choose **Back to today** to add work.

Solid amber means the service is due or overdue. Amber with a **?** means
the records leave a deadline unknown. Choose **All services** to see every
active reminder, with separate counts for due and unknown services.
A service lamp stays dark when the service is current, the first visit
is still within its interval or there is no active reminder.

**Work** lights amber for work in progress. A record without a start
or completion date stays in the queue with the lamp off.
**Squawks** lights amber for open reports and red for an unreleased
driving restriction. These are archive reminders. Shadetree doesn't read the car's
sensors. You can toggle lamp labels in the [header](#workshop-dashboard).

The license plate lights amber when it's time to renew the registration.
Select it to see coverage, the renewal deadline and past terms. The warning starts on the term's
reminder date or, if absent, the number of days before renewal set under
**Site settings → Defaults**. A blank setting gives 30 days of warning.
Enter 0 to wait until the deadline. The lamp follows the vehicle's
registration deadline. Shadetree does not track a separate expiration
for a personalized plate.

**Look ahead** shows today's workshop date below the lamps. Open it and
move either slider to advance the date or add distance to the latest
reading. The banner keeps the recorded odometer. On a phone, the
collapsed bar shows the time and distance you added. Reopen it to see
the projected date and mileage.
You can check mileage and registration renewal before setting up service
reminders. Without a known odometer, you can still advance the date.
A dashed lamp with a plus marks a newly reached service deadline or
registration warning. **Newly due** lists registration only when you
reach the renewal deadline.

For example, 500 miles of DEF range at 12,000 miles gives an estimated
limit of 12,500 miles. At 12,120 miles, a 400-mile trip reaches that
estimate. The lamp stays lit. Advancing the date alone uses no range.
You can still save a warning without the odometer. If you only see a
percentage, choose **Low level**. If there’s no number, choose **Warning
without a reading**. These reports keep the warning visible without
assuming how far you can drive.

Choose **Look ahead** again or press Escape in the controls to hide the
sliders and keep the projection. Return both sliders to zero to see
today's reminders with the controls open. **Back to today** also closes
the controls. If the service records change during a projection, reload
the page to start from the updated records.

From a service lamp or **All services**, members and administrators can
choose **Set up** to select or create a workshop service. Pick a symbol
or crop a custom image. Use a silhouette on a transparent background
or dark ink on white. Saving the symbol
changes it across the workshop. Adding an owner interval applies only to
the vehicle on this page. For example, set a brake inspection every 12
months or 10,000 miles. The first limit reached since the last credited
visit makes the inspection due.

If Shadetree cannot confirm a symbol or interval change, save again in the
same tab. It checks the saved record before retrying. You can close and
reopen **Set up** to resume an unconfirmed change. New entries keep their
original fields and retry key until confirmed or discarded. Discarding a
draft cannot undo a save that reached the server. Confirming a symbol
keeps your unsaved interval. If someone else edited the record, review
their changes before saving.

On a new car with no recorded inspection, the lamp stays dark through
12 months and 10,000 miles. Once either limit is exceeded, **?** prompts
you to check the history. **Look ahead** lists that change under **Check
history**. Shadetree counts age from **First in service** in **Edit vehicle**.
If a date or reading needed for the comparison is missing, the lamp shows
**?**. A mileage-only interval needs just the odometer.

Choose **Schedule** for the [full list of intervals](#managing-service-schedules),
including disabled rules and manufacturer recommendations.

**Recent history** starts with work. Choose **All activity** for other
records. Shadetree selects it automatically when the vehicle has history
but no visits. Consecutive fillups on the latest page expand as a group.

**Fuel** shows all fillups, total spending in each currency and the
number of purchases missing a price or currency. The totals include
older fills even before you load the next page.

**Costs** totals the vehicle's entire history by currency.
Select a category to review its timeline. Each completed workshop bill
counts once, even when split. Open work stays out of the totals. The
overview counts records missing a price or currency separately.

Choose **Retry** in a failed section to fetch just that data.
If a later page of files, logbook entries, fillups or work details fails, the
earlier results stay visible. If the retry fails, press Space or Enter
again without tabbing back to the button. On success, focus moves to
the first new result.

Choose **View timeline** for the full history, or choose a year, work
records or registration on the overview. Filter by year and record type.
Use **Recently added** to check an import in filing order. The year filter
always uses the record's local date. **Undated** keeps records with
missing dates visible. Bookmark the filtered page to return to it.
**Refresh** picks up new imports. Changes can shift the records on a page.

Select a work record in recent history or the timeline to open its own
page. **Pending** means neither date is recorded. **In progress** means
only the start date is known. Any completion date means **Complete**.
The page opens on **Activity**. Switch between the lamps to see
details, files, measurements and linked squawks. **Work record** includes
the provider, technicians, services, notes, wheel work and bill when available.

On a work record, **Squawks** shows the strongest warning among the linked
reports loaded so far. A driving restriction keeps the lamp red even
after the report closes. Select the vehicle name to check all active
restrictions on the vehicle.

Record **Odometer in** when the vehicle arrives if you know the mileage.
Choose **Complete work** when you’re ready to finish. If you
haven’t recorded **Odometer out**, enter it now. Choose **Same as in**
only after checking the mileage is unchanged. Saving records a separate
outgoing reading. A synthetic reading can’t close a work record.

Check the completion date and choose **Confirm completion**. Canceling
at this point keeps the outgoing reading and leaves the record open.
If the connection drops, choose **Check completion** to see whether
the save went through. Older completed records can keep missing mileage.

Under **Work record**, choose **Add services** or **Edit services**. Check
each service you performed, then choose **Save services**. You can search
the workshop catalog without losing earlier selections. A service can be
on the record even if this vehicle has no reminder for it.

Only completed work counts toward reminders. Rolling intervals use the
latest completed service. On a completed record, use **Credit toward schedule**
to select a fixed or one-time milestone the work covered. **No milestone**
keeps the service on the record without claiming a milestone. Uncheck a
service to remove it and its credit from this record.

Under **Activity**, add a note, [attach files](#original-files) or both.
Choose **Post update** when you’re ready.
Each update shows who posted it and when. Linked measurements appear
alongside the updates, newest filing first. Choose **Refresh** to see
someone else’s updates and files. Use the vehicle logbook for a diary
entry that belongs in the vehicle timeline on its own.

If the connection drops, keep the page open. Choose **Retry save** or
**Retry update** to resume the same save. Leaving the page loses the retry.
**Discard retry** leaves any uploaded originals in the archive. Check
activity before posting again. Use the [API](design.md#work-records)
to correct a post or edit other work record details.

Expand a linked measurement, wheel change or tire mounting for details.
A squawk shows the outcome of this visit alongside the current report.
Completing a visit leaves any driving restriction in force until released.
**Photos & files** includes originals linked to the visit, its intake and outgoing
readings, squawks, measurements and service mountings. Select a thumbnail
or file name to open the file. Choose **Activity timeline** to return to
the same filters, sort order and page.

Expand other timeline records to inspect them and open linked originals.
Wheel changes show each wheel by name or mark its position as removed.
Source times show the recorded offset. **Recently added** uses the browser's
clock for filing times. Each expansion checks the record and any linked
odometer reading. If a date or reading
has changed, refresh the page to see the corrected history. Measurement
details retain the original decimal digits, including trailing zeros.
Older browsers that cannot preserve those digits ask you to upgrade.

**Copy for agent** on a record copies the vehicle ID and its API address.
The reference carries no credentials. The agent needs its own access
unless [guest access](#guest-access) permits the read.

### Managing wheel sets

Open **Wheels** and choose **Set up wheels**. This fills in the first
set saved with the vehicle. You can rename **Road wheels** and add a
description to help identify the set in the garage. After setup, use
**Add wheel set** for another set.

The **Wheel sets** table lists the installed set first. Each row shows
one set, including any differences between the front and rear axles.
Select any set's name to see individual rims, markings, tire measurements
and files. The diagram shows the recorded layout for a motorcycle, a
four-wheel vehicle or a truck with dual rear wheels. Custom layouts
list the positions individually.

Choose a motorcycle, car, dual rear wheels or custom positions. Enter
diameter and width in inches and signed offset (ET) in millimeters.
Leave unknown values blank.
Enter sizes once or give the front and rear different sizes.
Select **No tires recorded** for bare rims or unknown tires.
A mounting date records when a tire went on the rim. It does not tell you
when the tire was made.

For the first set, choose **On the vehicle** if you know the installation
date. Add other sets in storage. Use **Mount tires** to fit tires to stored
wheels. If a rim has an earlier mounting, enter the new mounting date so
the archive can check that the two periods do not overlap.

- Choose **Swap wheels** on the vehicle. If several stored sets have
  mounted tires and the right wheel count, choose the incoming set.
  Check which set goes on and which goes into storage, enter the date
  and optional odometer reading, then choose **Record swap**. Both sets
  keep their tires. Shadetree uses the last or preferred positions when
  they still match. Check the positions if the layout is uncertain.
- Choose **Install wheels** when nothing is fitted. To leave the vehicle
  on stands, select the installed set's name and choose **Remove without
  replacement**.
- **Replace tires** on a set's row changes all tires, the fronts or
  the rears. Check the suggested sizes before saving. Replacing tires
  in storage needs no odometer reading. Select a stored set's name to
  **Dismount tires**. Retire the removed tires only if their service
  life has ended.
- Enter changes oldest first. One odometer reading at the change covers
  all affected positions. Leave it blank if unknown. Storage earns no
  mileage. A range shows different totals across the tires or rims. A
  partial total includes measured periods and any documented starting
  mileage for that tire. Driving 400 miles adds 400 miles to each wheel
  and tire. Replacing the tires keeps the wheels' installation date.
- Select a set's name and choose **Edit set** to change its name,
  description, acquisition date or notes. Use **Retire set** after
  selling a set. Dismount tires you keep first. Other mounted tires go
  with the wheels. Administrators can delete an unused empty set.
  Active vehicles must keep at least one set.
- Record a performed service on the completed visit separately. A visit
  in **Related services** can predate the equipment records. Its symbol
  alone cannot identify the physical wheels or tires involved.

If the connection drops, retry in the same tab. Reopening a wheel action
brings back the unconfirmed operation. Discarding the retry leaves any
saved change intact. Use the [individual API](design.md#wheels-and-tires)
to rotate wheels, move one wheel, correct an entry or reuse a loose tire.
Use the API to update dimensions on existing rims or record starting
tire mileage with its source.

### Managing service schedules

Viewers can read the catalog and vehicle schedules. With [guest access](#guest-access)
enabled, signed-out visitors can also read both pages, including interval notes.

Open **Service catalog** from the fleet to find a service by name or
description. Members and administrators can add services, change their
names and descriptions, and choose dashboard symbols. These changes apply
to every vehicle. Retiring a service stops its reminders across the fleet.
Only an administrator can retire it. Earlier work keeps the service name.

Open **Schedule** on a vehicle to see its manufacturer and owner
rules, including disabled ones. Search the notes for a handbook page or
filter by source or status. Expand a row to see the notes and, when
available, follow the link to the visit that set the deadline.

Choose **Add interval** or expand a rule and choose **Edit interval**.
Set a distance, a number of months or both. The first limit reached makes
the service due. A separate first limit replaces both ordinary limits for
the initial cycle. The calendar starts on the chosen date or the vehicle's
first day in service.

- **Rolling** starts the next interval from the last completed service.
- **Fixed** keeps the original milestones. Work at 29,000 miles can count
  toward the 30,000-mile milestone without moving the next one.
- **One-time** ends after the first milestone receives credit.

On the completed work record, choose **Edit services** to credit the next
milestone. Use the [API](design.md#service-schedules) to credit a different
occurrence, for example when filling in older work.
To change a credited milestone's targets, disable its rule and add another.
You can disable one vehicle's interval without affecting the rest of the fleet.

If a save is interrupted in the catalog or schedule, choosing **Add** or
**Edit** on the same page reopens the unconfirmed draft. Save again to
check the server and retry. **Discard unconfirmed entry** clears the
draft. It cannot undo a save that reached the server.

### Editing a vehicle

Members and administrators can choose **Vehicle details → Edit vehicle**
on the vehicle dashboard.
Only the garage name is required. Use **Identity** to preview the name,
model year, marque, model, trim and generation in the fleet. Shortening
an imported name leaves its records and links intact.

Use **Factory build**, **Powertrain**, **Paint & trim** and **Identifiers**
to copy details from the build sheet or labels on the vehicle. Leave
unknown fields blank. A build year is enough if the month is unknown.
**Factory color** and **Paint code** are separate, so a name such as
Ocean blue can sit alongside a code such as `031`. Under **Ownership**,
you can change the default unit for future readings or retire the vehicle
while keeping its history.

Under **Tire pressures**, copy the manufacturer’s recommended cold
pressures from the door jamb label or owner’s manual. Choose the unit
printed there. Enter **Front**, **Rear** or both. If the manual lists
several combinations, save one and use **Source and conditions** to
identify its tire size or load. **Vehicle details** shows the saved values.
Clearing both pressures also removes the unit and source. Changes leave
earlier measurements intact.

Under **Appearance**, select the swatch or enter a six-digit hex color.
The display color tints the dashboard banner and frames the thumbnail.
**Clear color** removes the display color. Neither action changes the paint
code.

The dashboard uses the same square thumbnail as the fleet and vehicle
picker. It shows racing stripes if the photo is unavailable. Narrow windows
hide both the photo and the stripes to leave room for the readings.
The banner keeps the vehicle’s color at every width.
Select **Choose thumbnail** or drop a picture on the button, then
select **Use crop** to preview it. Saving attaches only the crop. Earlier
thumbnails remain attached. Use **Add document** to keep the full photograph.

A dot marks each section with unsaved changes. **Save changes** saves
all sections and returns to the dashboard. **Cancel** discards the draft.
If the connection drops during a save, retry in the same tab. If someone
else edited the profile, copy your changes before reloading to review theirs.

### Original files

Choose **Files** in the vehicle panel to browse all attachments. This includes files attached directly to the
vehicle without a dated record. Select the name in the vehicle banner to
return.

Select a file name or thumbnail to open its own page. The picker selects
the vehicle if the file appears in exactly one vehicle's history. Otherwise
it selects the fleet, even when you follow a bookmark.

With previews enabled, scroll through a PDF or enter a page number. Use
**Fit width**, **Fit page** or the zoom buttons to read the fine print.
**Expand reader** fills the browser window. Press Escape to return. With
the pages in focus, Page Up and Page Down change pages and + and − zoom.
For photos, **Actual size** shows the preview at its pixel dimensions.

**Open PDF** loads the whole original into a new tab, even without the
renderer. Use the browser's viewer to search or copy embedded text and
print. Keep the file page open if you need to reload the PDF tab. Bookmark
the file page to return later. Browser settings may send PDFs to a
download instead. **Download original** saves the complete file in its
original format. This also works for files without previews, such as exports.

**Copy for agent** copies the media ID, SHA-256 digest and links to the
file page, metadata and original. Paste this reference into a session
that already has access to the workshop. The reference carries no token,
session or file contents. With [guest access](#guest-access) enabled,
anyone who can reach the server can follow the links without signing in.
If clipboard access is blocked, copy the selected text manually.

Members and administrators can choose **Add logbook entry** in **Logbook**
or **Timeline** to record a dated observation. Choose **Add document**
in **Files** to keep photos, scans and exports. The vehicle form’s
source and caption apply to every selected file. An export from Road Trip
or LubeLogger stays intact for later transcription or import. The dashboard
does not parse it into individual records.

On a vehicle or a work update, use **Camera** for a new photo or video,
**Library** for existing photos and videos or **Files** for any file.
The browser controls which choices appear. On an iPhone or iPad you may
need to choose **Photo Library** from a menu. On a computer, **Camera**
may open a file picker. Shadetree keeps the file the browser supplies.
Your device may convert a photo or video before handing it over.

Each selection adds to the list. Choose **Remove** to drop an item before
saving. You can attach a file even if the browser cannot preview it.
Each file can be up to 128 MiB. Select **Upload and attach** on the vehicle
or **Post update** on the job to send the files.

Keep the page open during an upload. The browser saves each original, then
links it to the vehicle. **Retry remaining files** reuses the same request
keys on that page. Stopping a batch or leaving the page can leave a saved
original without a link. Administrators can check the upload list through
`GET /api/v1/media` before uploading another copy.

### Logging a fillup

Members and administrators can choose **Fillup** in the header. Check
the vehicle before entering a purchase. A new fillup starts at the
time you opened the page in the device's time zone. Tap the pencil
beside the time to edit it, just as in **Measure**. Changing the day
clears the clock so an older receipt can have just a date.

Enter the odometer and check **mi** or **km** beside it. **Trip** shows
the distance from the preceding fillup when the readings are comparable.
Check an unusual distance before saving. You can still record a short
trip or a gap in history.

If the form cannot check recent fillups, choose **Retry** below the
odometer or enter the units and amounts manually. You can save without
the trip check. A successful retry restores suggestions and leaves your
edits in place.

Use **Camera**, **Library** or **Use GPS** just below the odometer.
After a photo, tap **Enter totals** to jump to the pump volume.
**Use GPS** requests one location fix and leaves the arrival time alone.
Expand the nearby list to see past purchases within 100 m from
this vehicle's latest 50 fillups. Tap a station to use its name. Tap the
map to adjust the pin. Tap a point, drag the map or use the arrow keys,
then select **Use pin**. This replaces GPS accuracy with a manual
position. **Clear** removes the position from the purchase.

When a fillup has a position, including when you resume a draft, the
browser requests tiles directly from `https://tiles.openfreemap.org`.
The provider sees the browser's IP address and the area being viewed.
The pin coordinates, past fillups and photos stay out of tile requests.
No API key or server configuration is needed. If the browser cannot reach
the provider or use WebGL, the pin and past stops still work on a local
grid. You can save without waiting for the map.

While the pump runs, tap a suggestion or enter a grade, station or
temperature. Once it stops, enter the volume and optional total.
Compare the calculated unit price with the pump. Check **Partial fill**
if you left space in the tank. Expand **Units, notes & more** to change
the pump unit or currency, mark a gap or add notes.

The strip at the bottom holds pump, receipt and other photos of the
stop. The four spaces expand as you add more. Tap a thumbnail to
review the photo, remove it or choose its date, GPS or temperature
independently. The browser controls which metadata reaches the page.
Without a recorded UTC offset a photo supplies only the day.
**Save fillup** saves the purchase and reading first, then uploads and
attaches each original. Open any row in **Fuel history** to check the
details and receipts.

**Resume** reopens the draft for this account and vehicle in the
same browser. Text and photos stay in browser storage across sign-out
until saved or discarded. Use **Discard draft** before leaving a shared
device if you do not want that local copy. Clearing site data or browser
eviction can also remove it. If storage is unavailable, keep the page open.
If another tab changes, saves or discards the draft, reload the stale
tab and check **Fuel history** before entering the purchase again.
After an interruption, retry from the draft to finish the same purchase.
Discarding it cannot undo a confirmed write or remove an uploaded file.

## Interactive API reference

Open `/api/v1/docs/` on the archive's HTTPS hostname or use
[the local explorer](http://127.0.0.1:8080/api/v1/docs/). The page and
[`/api/v1/openapi.json`](http://127.0.0.1:8080/api/v1/openapi.json) are
public. They contain synthetic examples. The binary serves the page,
scripts and document on the same origin. The proxy rule above covers all
of them.

1. [Issue a token](#local-fleet-api) and enter just the token under
   **Authentication**. A viewer has read-only fleet access and can change
   its own [profile picture](design.md#profile-pictures) and display preferences.
2. Open **List fleet vehicles**, select **Test Request** and send it.
   Leave `status` at `active` or select `retired` to find a former vehicle.
   The response includes the ID to use for a profile request.
3. Reload the page to clear the token. Keep copied requests private.
   They can include the authorization header.

**Writes change the running archive.** Replace the sample `Idempotency-Key`
with a fresh UUID for each new record. In **Record a fuel fill**, replace
the sample vehicle ID with one from the fleet. Include `odometer` to save
the reading in the same request. See [vehicle history](design.md#vehicle-history-api).

To find the next sticker deadline, open **Check fleet renewal deadlines**.
Use **Record a confirmed registration** for a completed renewal. Attach
the notice to the expiring term and the receipt to the new one. See
[registration renewals](design.md#registration-renewals).

Use **Plan or record an event** to save a trip or track day. You can leave
the vehicle list empty. Find the plan under **List fleet events**. Use
**Update an event** to add cars and trailers, then record actual attendance.
Copy the ID into `event_id` on a listed vehicle's squawk, measurement set,
logbook entry or expense. Use **Find fills during an event** or **Find odometer readings
during an event** after saving both actual dates. A reading can appear on
several events without any manual assignment.
See [events and logbook](design.md#events-and-logbook).

For [wheels and tires](design.md#wheels-and-tires), create a wheel and
a tire, then use **Create a tire mounting** with their IDs. Use **Create
a wheel change** to install the assembly. **List tire mileage** shows
the measured distance once you have readings at installation and later.

To try the [workshop workflow](design.md#workshop-history), use **Report
a concern** and keep the returned ID. **Record a job or shop visit** can
link that ID and the services performed. Replace the sample IDs with
values from the archive. After saving the visit, read the squawk again
for its current ETag and use **Add a finding or record a decision**.

For [maintenance reminders](design.md#service-schedules), use **Define a
service schedule** with an existing vehicle and service. Set `enabled` to
true and use **Check fleet service reminders**. A rolling rule without
known work or an explicit first cycle shows `unknown`. The
`within_first_interval` flag means no visit is expected yet.

Use **Record a standalone expense** for a purchase such as an extended
warranty. For a mixed shop bill, enter the total and `splits` on the
visit. **List work costs** shows each share once. See
[expenses and work costs](design.md#expenses-and-work-costs).

For a [pad check](design.md#measurement-records), use **List measurement
metrics** to find the thickness metric or **Define a measurement metric**
to create one with `result_kind` set to `numeric`. In **Record a measurement
set**, replace the vehicle ID, date, metric ID and four depths. Keep the
same metric ID for all four positions. Remove positions you did not check.

For a pump receipt, use **Upload an original**, then **Attach a file to
a record** with the returned media ID, the fill ID and a new key. See
[media and attachments](design.md#media-and-attachments).

To correct a record, read it individually. Copy the full response body
into the replacement request and its quoted `ETag` into `If-Match`.
Edit that body before sending it. For file metadata, remove the computed
`byte_size` and `sha256`. For a [squawk](design.md#squawks), use only
the report and plan fields and supply a reason. Omitted optional fields
are cleared. Repeat the lists already on a visit or explicitly clear
them with `[]`. For measurement sets, keep every reading ID. An administrator
can use **Withdraw one measurement** with the set’s current ETag.

An administrator can use **List uploaded originals** to find a lost file
ID. To [withdraw a record](design.md#withdrawing-records), copy its current
quoted `ETag` into `If-Match` on the corresponding DELETE request. Withdrawing
an attachment leaves its original downloadable. Withdraw the original to
stop all future downloads of that file.

Withdrawing a fill keeps its reading and returns the linked ID in
`Retained-Odometer-Reading-ID`. To withdraw both, add
`?withdraw_odometer=true` and send the reading's quoted ETag in
`If-Match-Odometer` alongside the fill's `If-Match`. Another active use
of the reading blocks the whole request.

## Local fleet API

Use a fresh PostgreSQL 19 database and synthetic records. The image and
all database commands take one `SHADETREE_DATABASE_URL`. The login can
assume the database owner for migrations and for user, passkey and token commands.
It never needs to be a PostgreSQL superuser.

For a new, dedicated PostgreSQL container, mount
[`deploy/init-archive.sh`](../deploy/init-archive.sh) at
`/docker-entrypoint-initdb.d/10-shadetree.sh` read-only. Keep the image's
default `postgres` user and database. Supply separate private values for
`POSTGRES_PASSWORD` and the single-line `SHADETREE_DB_PASSWORD`. The script
uses the latter for the `shadetree` login. It runs only on an empty volume.
Changing a variable later does not rotate a password.

Alternatively, run this once in `psql` as the PostgreSQL administrator,
connected to the maintenance database. Choose unused names on a shared
server. The archive and login names can differ.

```sql
CREATE ROLE shadetree_owner NOLOGIN;
CREATE ROLE shadetree LOGIN;
\password shadetree
GRANT shadetree_owner TO shadetree WITH INHERIT FALSE, SET TRUE;
CREATE DATABASE shadetree OWNER shadetree_owner;
```

1. Run `just build`. Set `SHADETREE_DATABASE_URL` privately to a
   `postgres://` or `postgresql://` URL with the application username,
   host and database. The CLI ignores inherited `PG*` variables, including
   `PGPORT`, `PGPASSWORD`, `PGSERVICE` and `PGSSLMODE`. An omitted port
   defaults to 5432. Put any nondefault connection settings in the URL.
   Percent-encode reserved characters in credentials.
   Keep connection strings and tokens out of shell history and logs.
2. Run `dist/shadetree start`. It migrates the database, checks its
   history and grants, then listens on `127.0.0.1:8080`. Set
   `SHADETREE_LISTEN` to another loopback IP and port if needed. The
   development listener speaks plain HTTP. In a container, loopback
   is private to its network namespace.
3. In another private terminal with the same database URL, create the first
   administrator. You can [manage subsequent users through the API](#managing-users)
   or use the CLI examples for each [site-wide role](design.md#account-roles).
   The default is member, including for the first account.

   ```sh
   dist/shadetree user add editor --admin
   dist/shadetree user add operator
   dist/shadetree user add reader --viewer
   ```

   Choose a nonempty username without a leading dash, control characters
   or surrounding whitespace. Reusing a name leaves the existing account
   unchanged and returns an error, even if the account is disabled.

   To change an existing account, use `dist/shadetree user set-role reader --member`.
   Choose exactly one of `--viewer`, `--member` or `--admin`. All sessions and tokens
   use the new role on their next request. Changing the role leaves disabled
   accounts disabled. Both commands return `id`, `role` and the compatibility
   field `is_admin` as JSON.

   In a development container named `shadetree`, use
   `docker exec shadetree /shadetree user add editor --admin` for the first example.

4. Run `dist/shadetree token issue operator workshop`. The JSON result
   includes the revocation `id` and the client `token`. This is the
   only time the secret is shown. Store both privately. An optional
   final RFC 3339 instant limits the token lifetime. If output fails,
   use the ID from the diagnostic to revoke the credential.
5. Request `GET http://127.0.0.1:8080/api/v1/vehicles` with one
   `Authorization: Bearer <token>` header. Keep the token out of URLs.
   Viewers can read the [fleet summary](design.md#fleet-api),
   [full profiles](design.md#vehicle-profiles), history and original files.
   All roles can [identify their account and save personal preferences](design.md#personal-preferences).
   Members and administrators can also create and edit records and upload
   originals. Only administrators can list uploads or withdraw records.
   A valid token with insufficient access receives HTTP 403.
   Use `dist/shadetree token revoke ID` to withdraw a credential.

## Upgrading a rewrite database

Review the migration and access changes below for each version you cross.
[The v0.1.0 rewrite](releases/v0.1.0.md) introduced the current archive,
[v0.1.1](releases/v0.1.1.md) expanded account access and
[v0.2.0](releases/v0.2.0.md) added the web UI through migration `0026`.
[v0.2.1](releases/v0.2.1.md) applies migrations `0027` through `0038`.
[Back up and verify a restore](#backup-and-restore) before upgrading.
Stop all older writers, then run the new image with `start` or
[apply migrations separately](#separate-migrations). To roll back,
restore the pre-upgrade database with its matching image.

**Review existing tokens before upgrading.** Every enabled account can
download original files, including receipt details and embedded photo
locations. Tokens also grant access to full profiles, odometer readings,
fuel fills, registrations, events, logbook entries, workshop history,
schedules, measurements, wheels, tires, expenses, work costs and attachments.
Revoke tokens whose holders should have less access. There is no
summary-only token scope.

### From v0.2.0 to v0.2.1

Update clients before switching images. Event requests and profile picture
paths changed. Read a fresh copy and its ETag before replacing a record.
Preserve fields you don't intend to change, including newly added fields.

**Profile picture clients** must use `/api/v1/users/{id}/picture` for GET,
PUT and DELETE. The `/api/v1/me/picture` route was removed. Get your ID from
`/api/v1/me`. An empty picture now returns 204 with the ETag needed for
the first upload. Existing administrator tokens can change pictures for
any enabled account. See [profile pictures](design.md#profile-pictures).

**Completing work** with `PUT /api/v1/work-records/{id}` now requires
`odometer_out_id` to reference a retained, nonsynthetic reading on the
vehicle. Otherwise the request returns 422. You can
[record the outgoing mileage](design.md#work-records) first and then
read the visit again for its new ETag. Previously completed visits and
imports of completed work can retain gaps in mileage.

Migration `0038` leaves recommended tire pressures unset on existing
vehicles. Clients replacing a profile must preserve the pressure fields
from GET unless they intend to change or clear them.

Migration `0037` leaves existing measurements unmarked, even if the
metric name mentions DEF. Only an explicit `def_report` affects the DEF
lamp. Preserve that field on each reading when replacing a measurement set.

Migration `0036` adds work journals. Existing vehicle logbook entries,
job notes and attachments stay in place. The migration creates no posts
from historical records.

Migration `0035` assigns the Wheels symbol to untouched starter entries
for Wheel Change, Tire Mounting and Tire Rotation. Workshop edits stay
intact. For other services, choose the Wheels symbol in the service
catalog to show their completed visits under **Related services**.

Migrations `0032` through `0034` add starting tire mileage, wheel
dimensions and set ownership. Each retained vehicle without an assigned
set gets **Road wheels**. Existing sets, wheel markings and mileage
history stay intact. The upgrade leaves the new specifications, layout
and dates unknown. Clients replacing individual wheels, sets or tires
must preserve new fields from GET when sending PUT. Creating a vehicle
now creates its first set. Supply `initial_wheel_set` with the vehicle
or reuse **Road wheels** instead of creating a duplicate. An active
vehicle must retain at least one owned set.

Migration `0031` creates an empty guest consent table. The upgrade
leaves the fleet private. [Guest access](#guest-access) requires both
explicit consent through the CLI and `SHADETREE_GUEST_ACCESS=enabled`.

Migration `0030` adds optional factory details to existing vehicles.
Imported names, notes and identifiers stay as entered. Update clients
that replace vehicles to preserve the full profile from GET. Omitting
fields on PUT clears them, including the new build details.

Migration `0029` adds optional service symbols and leaves existing services
and schedules unchanged. Reminders without symbols share the wrench lamp.
When replacing a service, retain `indicator` or `indicator_png` from the GET
response unless you mean to change or clear the symbol.

**Update event clients before upgrading past v0.2.0.** Migrations `0027`
and `0028` keep each event ID, dates, notes and linked records. Each former
vehicle becomes one entry in `vehicles`. Existing readings retain their IDs
and have unknown origin. The upgrade leaves both participation flags unknown
and keeps separate events distinct. Allow time for PostgreSQL to validate
the new foreign keys.

Move `vehicle_id` into a `vehicles` entry. Move `odometer_in_id` and
`odometer_out_id` into that entry’s `odometer_readings` array, each as
`odometer_reading_id` with role `start` or `finish` respectively. Use GET
and PUT with the current ETag to edit the complete list and its links.
The former event PATCH route is gone. To retry an
earlier creation, submit the same fields in the [new shape](design.md#events-and-logbook)
with the original key. Leave new fields unset to preserve the receipt.

Preserve `origin` when replacing an odometer reading. Omitting it clears
the origin. A synthetic reading could then count toward current mileage,
service reminders and tire mileage.

### Earlier upgrades through v0.2.0

Migration `0026` preserves earlier squawk attempts when a visit or report
moves to another vehicle. Allow time during startup for PostgreSQL to lock
and rewrite `work_record_squawks` and validate its foreign keys. Stop older
writers before migrating. They use the previous unique key when saving
visit outcomes. No new configuration is required.

Update import clients to handle 422 for unavailable references in submitted
fields. A missing record in the URL still returns 404. New and replacement
records must have [consistent local dates and times](design.md#local-dates-and-times).
Actual dates must be in 1885 or later and at most one day ahead of the
workshop date. An upgrade leaves saved dates unchanged. An exact retry
of a previous creation still returns its original receipt.

Migration `0024` uses the workshop day for fleet status and reminders.
Check **Site settings → Defaults** after upgrading. A confirmed sticker
can advance a renewal deadline even when its start date is unknown.
Migration `0025` gives the overview, service reminders and open tire
installations the same [current odometer](design.md#current-odometer).
Both migrations update reporting views and leave saved records intact.

Migration `0023` adds [profile pictures](design.md#profile-pictures).
Existing accounts start without a picture. Anyone signed in, including a
viewer, can see pictures and update their own by token or browser session.
The standard proxy rule covers `/api/v1/users/{id}/picture`. PostgreSQL
backups include the pictures.
No new configuration is required.

Migration `0022` lets the application login update the display name of a
browser session. Existing names and sessions are preserved. No new
configuration is required.

Migration `0021` gives administrators the [user management API](#managing-users).
**Existing admin bearer tokens gain account management access**, including
creating other administrators and issuing invitations. Review integrations
that hold admin tokens before upgrading. Use a member or viewer account
where possible. Existing users, passkeys and pending links are preserved.
The application login gains limited account, link and token revocation
grants. No new configuration is required.

Migration `0020` preserves the installation name, time zone and registration
warning period. **Review any existing `site_settings.name` before upgrading.**
The name becomes public on `GET /api/v1/site`. The standard proxy rule
already covers `/api/v1/site` and its subpaths. No new environment variables
are required. See [workshop identity](#workshop-identity) to customize the site.

Migration `0019` links sessions directly to their local accounts. It preserves
existing sessions, revocations and the original passkey verification times.
Clients should identify a browser by its session `id` and treat `passkey_id`
as optional. To add or revoke a key through an existing session, verify
a passkey on that browser within the previous five minutes.

Migration `0018` assigns a random passkey handle to every account and
adds passkeys, sessions and enrollment links. Existing tokens and roles
stay valid. Set `SHADETREE_WEB_ORIGIN` only when ready to enable
[browser sign-in](#browser-sign-in).

Migration `0017` grants the application login read and update access to
`users.preferences`. It leaves existing settings intact. Allow GET on
`/api/v1/me` and GET and PATCH on `/api/v1/me/preferences` through the
proxy. Existing tokens, including viewer tokens, can change the display
preferences of their own account. No new configuration is required.

Migration `0016` adds an optional [thumbnail and chart color](design.md#vehicle-icons-and-colors).
Existing vehicles start with both unset. Clients replacing a profile
must preserve `display_color` and `thumbnail_attachment_id` to keep them.
Older clients that drop these fields on PUT will clear the selection.
The original and its attachment remain available. No new settings or
proxy routes are required.

Migration `0015` grants access to standalone expenses, their attachments,
visit splits and the work cost report. All enabled accounts can read
these records, including payment labels. Clients editing visits must
preserve any existing `splits` or explicitly send `[]` to clear them.
Omitting an existing allocation returns 422. Unsplit visits keep the
same JSON shape. A visit or expense whose individual GET would exceed
the 64 KiB PUT limit now returns 422 on write. Shorten the notes or
combine similar shares before retrying. No new settings are required.

Migration `0014` updates the wheel distance view. A tire can show fewer
known miles or an incomplete total if a reading falls outside an installation.
The original readings and links remain available for correction.

Migration `0013` grants access to wheels, tires, mounting and installation
history, mileage and tire attachments. Service credits now include
`work_record_service_id`. Existing records and tokens stay unchanged.
Allow the new routes through the proxy. No new settings are required.

Migration `0012` grants access to events, logbook entries, their attachments
and event links on squawks. It adds a view for checking references during
withdrawal. Existing records and tokens stay unchanged. Clients editing
squawks should preserve `event_id` and `event_phase` unless changing the
link. Allow the new routes through the proxy. No new settings are required.

Migration `0011` grants access to service schedules, their attachments
and milestone links on work records. Existing work can count toward rolling
intervals. The migration creates no rules and assigns no milestones.
Clients editing a visit should retain `service_schedule_id` and `occurrence`
on each credited service unless correcting that credit. Allow the new
service schedule and reminder routes through the proxy. No new settings
are required.

Migration `0010` grants the application login access to metrics, observations,
readings and both measurement attachment targets. It allows reference checks
on event and tire IDs. It leaves existing records and tokens unchanged.
Allow PATCH and DELETE on the measurement routes through the HTTPS proxy.
Allow up to 128 KiB for measurement set replacements so clients can send
all reading IDs. No new application settings are required.

Migration `0009` grants the application login access to workshop history
and adds the technician directory. It leaves existing data unchanged.
Every account can see technician IDs, names and inactive status. A blank
display name exposes the username. Members and administrators can record
decisions, including release of a restriction. Allow PATCH and DELETE
on the relevant routes through the HTTPS proxy. No new settings are required.

Migration `0008` grants access to registration history, the renewal view
and the registration target for attachments. It leaves stored records
unchanged. Existing tokens can read registration details, including
historical plates and payment labels. Allow DELETE on
`/api/v1/registrations/{id}` for administrator withdrawals.

Migration `0007` preserves existing records and rebuilds the unique indexes
for fuel readings and attachment links. Only active rows reserve those
relationships. The application login gains access to the reading reference
view and permission to set `deleted` on fills, readings, files and links.
Existing administrator tokens can now list uploads and withdraw records.
Allow DELETE on the [withdrawal routes](design.md#withdrawing-records)
through the HTTPS proxy.

Migration `0006` grants the application login permission to update
`vehicle_id` on fuel fills and odometer readings. It leaves existing rows
unchanged. Members and administrators can [correct the vehicle](design.md#correcting-the-vehicle)
through PATCH. Allow PATCH through the reverse proxy alongside GET, POST
and PUT.

Migration `0005` converts regular accounts to members and keeps
administrators as administrators. Existing tokens remain valid under
the same expiry, revocation and account rules. No one becomes a viewer
automatically. Use `user set-role USER --viewer` to remove write access.
Tools that read `users.is_admin` directly must switch to `users.role`.

Migration `0003` grants access to fuel and odometer history. Migration
`0004` grants access to originals and links. Both preserve existing rows.
Original files increase database and backup size. The previous binary
refuses the newer migration history. Keep a pre-upgrade backup for rollback.

Keep the same database and application login. Back up the archive and
stop the old server before starting the new image. The default `start`
command applies all pending files under a database lock, one transaction
per file. A failure rolls back that file and prevents startup. Earlier
files remain committed. Fix the cause and retry. A newer or incompatible
history stops startup too. Returning to an older schema requires restoring
a compatible backup. This process cannot upgrade a legacy installation.

### Separate migrations

The default login can deliberately assume ownership. To keep this power
out of the running server, run `dist/shadetree migrate` with the original
application login before each upgrade. Use the same login for `user`,
`passkey` and `token` commands. They require a current schema. Migrations grant
privileges to the login that runs them.

Provision another login for `dist/shadetree serve` and give it the
application privileges without permission to switch roles. Run this once as the
PostgreSQL administrator in `psql`.

```sql
CREATE ROLE shadetree_api LOGIN;
\password shadetree_api
GRANT shadetree TO shadetree_api WITH INHERIT TRUE, SET FALSE;
```

Set `SHADETREE_DATABASE_URL` for each invocation. The server checks
the schema and permissions without running migrations. Record routes
require a valid bearer token or an authenticated browser session except
for the fleet reads allowed by [guest access](#guest-access).

## Development

Use Git, just, jq, Docker with Compose and Buildx, Go with toolchain
selection and a C compiler for the race detector. Docker must run both
Linux amd64 and arm64 containers. Check `docker buildx inspect --bootstrap`
for both platforms and enable emulation for the other architecture.
Local builds load tags ending in `-amd64` and `-arm64` separately so they
work with the classic Docker image store. Compose uses the unsuffixed
tag for the Docker host's architecture.

Run `just version` from a checkout
to inspect the build without application settings. Use `just bindings`
for [storage bindings](design.md#record-bindings) and `just openapi` for
[API schemas and permissions](design.md#api-reference).
See [development and CI](design.md#development-and-ci) for the full gate.
`just ci` requires Node.js with npm and a current Chrome or Chromium.
Use the [Node version pinned for CI](../tools/_web/.node-version).
The recipes install the [locked development tools](../tools/_web/package-lock.json)
under `tools/_web` with npm lifecycle scripts disabled. The server and
deployment image have no Node or browser dependency.

`just browser-check` looks on your path and in the usual macOS application
locations. To choose another executable, run `just browser-check /path/to/chromium`
or set `SHADETREE_TEST_CHROME` to its full path before running `just ci`.
Each workflow uses its own temporary browser profile, virtual passkey,
database and local test server. The check fails if it cannot find a browser.
Run `just browser-area fillups` to check only fuel history and entry.
The other areas are `guest`, `preferences`, `capture`, `dashboard`, `services`,
`vehicle`, `wheels`, `timeline`, `journal`, `measurements`, `media` and
`administration`.
Run `just web-lint` for JavaScript and CSS linting or `just web-test` for
formatting, indicator, vehicle order, distance and trip tests without launching a browser.

`just test` and `just ci` start PostgreSQL 19 in Docker on
`127.0.0.1:55432`. Each integration test gets a disposable database.
`just db-down` removes the development container and keeps the volume.
`just db-destroy` also deletes that volume.

To use another dedicated test server, set `SHADETREE_TEST_DATABASE_URL`
to a lowercase `postgres://` or `postgresql://` URL. The test role needs
permission to create databases and roles. Never use production credentials
or a production server for these tests.

### Iterate on the UI

Run `just dev` after editing the checkout, then refresh the browser.
The [local stack](../deploy/compose.dev.yaml) builds both architectures
and runs `start` against its own PostgreSQL 19 volume. It keeps local
changes across rebuilds. It publishes no host ports or images.

**Run `just dev-clone` to discard local changes.** It copies the source
archive, replaces the local database and runs the checkout’s migrations.
Use it to rehearse an upgrade again or return to a branch compatible
with the source schema. It cannot downgrade a newer source. No changes
flow back to the source.

1. Use an existing Traefik network, HTTPS entry point, DNS challenge
   resolver and stable hostname. Restrict access to development clients
   and follow the [proxy logging precautions](#https-reverse-proxy).
2. Keep `.env.dev` private in the checkout root with mode `0600`.
   If upgrading, rename `DEV_DATABASE_URL` to `DEV_SOURCE_DATABASE_URL`.
   Remove the old variable so older checkouts cannot connect directly.
   Keep the existing Traefik values. Generate two different local
   passwords with `openssl rand -hex 32` and retain them for the life of
   the volume. Unset conflicting shell variables before running Compose.

   ```dotenv
   DEV_WORKSHOP_NAME='DEV Garage'
   DEV_ACCENT_COLOR='#b34700'
   DEV_HOSTNAME=ui.garage.example
   DEV_EDGE_NETWORK=traefik
   DEV_ENTRYPOINT=websecure
   DEV_CERTRESOLVER=dns
   POSTGRES_PASSWORD=replace-with-local-bootstrap-password
   SHADETREE_DB_PASSWORD=replace-with-local-app-password
   DEV_SOURCE_DATABASE_URL='postgres://shadetree:replace-me@db.garage.example/shadetree?sslmode=verify-full&require_auth=scram-sha-256'
   ```

3. Run `just dev-clone` for a populated workshop or `just dev` for an
   empty first install. Only cloning needs the source URL. Open the
   configured HTTPS origin after the health check passes.

Set either or both of the optional `DEV_WORKSHOP_NAME` and
`DEV_ACCENT_COLOR` values to distinguish the local copy from the source.
Quote the color so the leading `#` survives parsing. Use six hexadecimal
digits. A name override clears the copied abbreviation so narrow screens
also show the development name. Exported shell values take precedence
over the file. Empty or omitted values keep the corresponding source
settings. Only `just dev-clone` applies these overrides. Ordinary
`just dev` runs keep the saved local identity.

Use Node.js 24 and a trusted rewrite archive reachable from a Docker
container. The dump login must be able to assume `shadetree_owner`.
The URL accepts `sslmode` and `require_auth` query parameters. The dump
client reads the URL directly from the file. The local app never receives
it. The clone includes original files, user accounts and passkey records.
Protect the local volume like a backup. Sessions, bearer tokens and
pending enrollment links are excluded. Sign in again with a passkey
enrolled for the development hostname. A passkey enrolled only on the
local copy disappears at the next refresh.

Allow space for the current archive, the incoming archive and PostgreSQL
transaction logs. A failed dump or restore leaves the previous database
in place. The app stops for the database swap. If a migration fails,
fix the checkout and run `just dev` to retry or clone again to reset.

The first run builds the private renderer if missing. After renderer
changes run `just dev-preview` then `just dev`. Run `just dev-down` to
remove the containers while keeping the database volume. All checkouts
on one Docker host share the `shadetree-ui` project and its local data.

### Rehearse installation and restore

Use the tools for a [fresh Compose install](#fresh-compose-install) plus
curl and Node.js 24. Run `just install-check` to rehearse recovery and
development refreshes with synthetic data. It removes all three Compose
projects and their volumes on exit.
It leaves the legacy stack and its files alone.

It builds both images for both architectures, issues a member token and
creates a vehicle with a thumbnail and color, a registration, a track day,
a logbook entry, a pad check, a scheduled inspection with a split bill,
a warranty purchase, a mounted tire, a fill with a reading and an attached
file over HTTP.
It compares the costs, event links and matching fills,
the sticker deadline, next service milestone, installed wheel, tire mileage,
reading IDs and exact measurements before and after recovery.
It grants administrator access to set workshop details and publish a mark.
It creates a second user through the API, issues a passkey invitation and
checks that disabling the user cancels it.
It changes the account to viewer, saves a profile picture and preferences,
then restores a dump into a second project with fresh database passwords.
It checks the workshop settings, artwork, account, picture and preferences
and verifies the viewer cannot repeat an archive write. It restores
member access, retries the writes with the original token and keys,
compares the histories and checks both archive files byte for byte.
It checks JPEG previews before and after recovery, then stops the
renderer and verifies that a new upload still downloads intact.
