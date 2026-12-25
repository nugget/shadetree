# Shadetree

[![CI on main](https://github.com/nugget/shadetree/actions/workflows/ci.yml/badge.svg?branch=main&event=push)](https://github.com/nugget/shadetree/actions/workflows/ci.yml?query=branch%3Amain)
[![Latest release](https://img.shields.io/github/v/release/nugget/shadetree?sort=semver)](https://github.com/nugget/shadetree/releases/latest)
[![Go Reference](https://pkg.go.dev/badge/github.com/nugget/shadetree/cmd/shadetree.svg)](https://pkg.go.dev/github.com/nugget/shadetree/cmd/shadetree)
[![Go version](https://img.shields.io/github/go-mod/go-version/nugget/shadetree)](go.mod)
[![Apache 2.0 license](https://img.shields.io/github/license/nugget/shadetree)](LICENSE)

Shadetree is a self-hosted vehicle archive for home garages and small shops.
The goal is to keep service history, costs and receipts together so you can
trace the last oil change back to the invoice and see when the next one is due.

[Installation](docs/install.md#fresh-compose-install) · [Fleet API](docs/design.md#fleet-api) · [Archive design](docs/design.md#archive-schema) · [Roadmap](#roadmap)

## Status

With [browser access](docs/install.md#browser-sign-in) enabled, open the
workshop's HTTPS address, such as `https://garage.example/`, to sign in
with a passkey and browse the fleet. Switch vehicles from any page,
including settings, or select the workshop name to return to the fleet.
Adjust the vehicle picker's row colors separately in each browser.
Open a vehicle to see its odometer, registration, last completed work
and active squawks. You can start a fillup while the history loads and
retry a failed section on its own. [Browse the timeline](docs/install.md#vehicle-history)
by year or record type, or check an import in filing order.
Open a work record to see the visit's status, services, costs,
measurements, squawk outcomes and files together.
Members and administrators can [log a fillup](docs/install.md#logging-a-fillup)
with an odometer reading and photos from the pump. Reopen an unfinished
fillup in the same browser to resume it. They can also add dated
notes and attach photos, scans and exports. Select a file for its source,
checksum, download and **Copy for agent** reference. The optional
[preview renderer](docs/install.md#photo-and-pdf-previews) shows photographs
and lets you scroll and zoom through PDF pages. **Open PDF** sends the
original to your browser's viewer even when previews are off. A file
linked to exactly one vehicle selects it in the picker. Other files select
the fleet.
Uploading an export preserves the file. It does not create fuel or service records.

Administrators can [name the workshop](docs/install.md#workshop-identity),
publish a logo and app icons, and preview an accent color in **Site settings**.
Members and administrators can choose **Set thumbnail** and **Edit color**
on a vehicle to identify it in the picker and fleet. Choose or drop an
image to crop it in the browser for a vehicle, profile or workshop.
The dashboard and new passkey
registrations use the workshop name. Signed-in clients
can read the workshop address and contact details for work receipts.

Sign in without typing a username or naming a browser. Open the profile
menu for **Personal settings**. Select your name to set a
[profile picture](docs/design.md#profile-pictures) visible to everyone
signed in to the workshop. Choose your color scheme under **Appearance**.
Use **Vehicle order** to sort the picker and fleet alphabetically, by
recent use in this browser or in your own order.
Under **Sign-in and security**, rename your current browser or a passkey
and sign out other browsers individually. A synced passkey can sign in on a
new browser. Revoking the passkey through the API signs out every browser
using it. Integrations can keep using bearer tokens.

After [first-admin setup](docs/install.md#fresh-compose-install), administrators
can [manage accounts](docs/install.md#managing-users) and issue passkey invitations
through **Site settings → Accounts** or the API. If the account list
fails to refresh, retry the list without repeating the change. Recovery
requires a recent passkey sign-in on the administrator's browser.

Everyone signed in can read the shared fleet and download original files.
The [fleet list](docs/design.md#fleet-api) shows active vehicles by
default. Use `?status=retired` to find a former vehicle and its history.
[Viewers](docs/design.md#account-roles) have read-only access to the archive.
Everyone can save their own [color scheme and vehicle order](docs/design.md#personal-preferences)
across clients. Through the API, members and administrators can also create and edit
[vehicle profiles](docs/design.md#vehicle-profiles),
[odometer readings](docs/design.md#vehicle-history-api),
[fuel fills](docs/design.md#vehicle-history-api)
and [registrations](docs/design.md#registration-renewals).
Choose a [thumbnail and chart color](docs/design.md#vehicle-icons-and-colors)
for each vehicle. The fleet list includes both when set.
Check sticker deadlines across the active fleet, including renewals
recorded from a sticker with no start date. Fleet status and reminders
use the workshop time zone, or UTC if unset.

[File a squawk](docs/design.md#squawks) when a driver spots a problem
or a service light comes on. Record an [in-house job or outside visit](docs/design.md#work-records)
with the services performed, technicians and outcome for each concern.
A completed job earns service credit. Closing a squawk and lifting a
vehicle restriction are separate decisions.

[Split one shop bill](docs/design.md#expenses-and-work-costs) between
scheduled maintenance and an unexpected repair. Keep the invoice and
payment together. Record a standalone purchase such as an extended
warranty with its own receipt.

[Check fleet service reminders](docs/design.md#service-schedules) by date
and odometer. An oil change can restart a rolling interval. Completing
the 30,000-mile service early keeps the 50,000-mile target in place.
Keep manufacturer and owner schedules together and enable the rules
you follow.

[Plan a road trip or track day](docs/design.md#events-and-logbook).
Link preparation and follow-up squawks, find fills between actual trip
dates and keep notes or photos in the vehicle logbook. A pad check after
unloading can still point to the track day.

[Track wheels and tires](docs/design.md#wheels-and-tires) across street,
rain and track sets. Record a rotation or swap at one odometer reading.
Shadetree calculates mileage from readings taken while each tire was
on the vehicle and flags incomplete totals. Keep replacement receipts
and wear measurements with each tire.

Record a [measurement](docs/design.md#measurement-records) at any time.
Save one tread depth, all four pad thicknesses or a whole oil analysis
together. Attach a photo to one reading or a lab report to the set.

Log a fill and its odometer reading in one request, even when the pump
uses litres and the vehicle counts miles. If you picked the wrong vehicle,
[move the fill and reading together](docs/design.md#correcting-the-vehicle)
without losing the receipt. Withdrawing a fill keeps the reading by
default. If both were entered by mistake, an administrator can withdraw
them together when no other record uses the reading.

[Upload receipts and photos](docs/design.md#media-and-attachments) up to
128 MiB each. Attach one original to every record it supports and download
it from the vehicle’s attachment history.

Administrators can [find unattached uploads](docs/design.md#media-and-attachments)
and [withdraw mistakes](docs/design.md#withdrawing-records). Withdrawing an
original blocks all further downloads while preserving its bytes in the archive.

Explore these operations in the [interactive reference](docs/install.md#interactive-api-reference)
or use the [OpenAPI 3.1 document](internal/api/openapi.json) in your own client.

## Getting started

To try Shadetree locally, you'll need Git, [just](https://just.systems/),
curl, OpenSSL and Docker with Compose, Buildx and support for amd64 images.

```sh
git clone https://github.com/nugget/shadetree.git
cd shadetree
just install-check
```

The check verifies the branded browser pages, starts a passkey sign-in
and uses the admin API to create a user,
issue an invitation and disable the account. It creates a test vehicle with an icon and color, a registration,
a track day, a logbook entry, a pad check, a scheduled service with a split
bill, a warranty expense, a mounted tire, a fill with an odometer reading
and an attached file. It restores a backup into a second database,
checks workshop settings and artwork, the viewer's picture, preferences and
read-only fleet access, retries the
archive writes as a member and compares both downloaded files byte for byte.
It removes both stacks and their volumes when it finishes.

For a persistent development setup, [start a local archive](docs/install.md#fresh-compose-install)
with a fresh PostgreSQL 19 database. The [local API guide](docs/install.md#local-fleet-api)
covers `SHADETREE_DATABASE_URL`, accounts and tokens. There is no importer or
in-place upgrade from the [legacy application](docs/install.md#existing-installations).

## Scope

A single installation serves one fleet. People can share the work and
retain the original receipts, photographs and reports with its history.
Clients enter records through an authenticated API, including work
transcribed from paperwork. It must be possible to correct a mistake,
retry an uncertain submission and find the evidence again.

## Roadmap

1. **Foundation.** Retain the build, PostgreSQL test infrastructure and
   quality checks. Keep the earlier application in Git history.
2. **Schema.** Start with an empty PostgreSQL 19 database. Prove the
   relationships, attribution and reporting queries with synthetic records.
3. **Go records.** Generate SQL bindings from Go records. Check them
   against PostgreSQL grants and test the API with synthetic records.
4. **API.** The interactive reference covers the fleet, fuel, odometer,
   registrations, events, logbook entries, workshop history, squawks,
   measurements, wheels, tires, expenses, work costs and attachments.
   For imports, the API names the field to correct when a reference is
   unavailable or an [actual date](docs/design.md#local-dates-and-times)
   falls outside the accepted range.
   It shows the required role for each operation. Clients can identify the
   current account and update its profile picture and display preferences.
   Fleet summaries include the vehicle's selected thumbnail IDs and chart
   color. Service schedules use completed work to calculate the next
   deadlines across the fleet. The vehicle overview, service reminders and
   open tire installations share the [current odometer](docs/design.md#current-odometer).
   The API lets each person manage their own passkeys and sessions.
   Administrators can list, create, edit, disable and restore local accounts
   and issue or cancel enrollment and recovery links.
   Clients can load public workshop branding before sign-in and fetch
   [contact details and defaults](docs/design.md#workshop-identity) afterward.
5. **Browser.** The [dashboard](docs/install.md#workshop-dashboard) supports
   enrollment, sign-in, sign-out, vehicle switching, original files and
   notes. The vehicle overview shows active restrictions, recent activity
   and counts by year. Open work records from recent activity or the
   timeline. Expand other timeline records for details and evidence.
   Wheel changes show the wheel at each position. Recorded source times
   keep their offsets when viewed in another time zone.
   The vehicle page links to fuel history and the entry form. At the pump,
   compare trip distance and unit price as you type. Use device location
   to find nearby past purchases and adjust the pin on an OpenFreeMap
   street map or a local grid.
   Add multiple photos and choose which capture details to use.
   Each file has a linkable page. Authenticated clients can request
   a thumbnail, photo preview or individual PDF page. Members and
   administrators can set a vehicle's thumbnail and display color.
   The browser crops and sizes pictures before upload.
   The picker remembers its tint in this browser. Personal settings cover
   profile pictures, color schemes, vehicle order, signed-in browsers and
   passkeys. Members and administrators can open **About Shadetree** from
   the profile menu to check the [running version and release notes](docs/install.md#choosing-an-image).
   Administrators can also manage accounts, workshop settings
   and public artwork under site settings. CI exercises the embedded pages
   in Chromium and checks accessibility and responsive layouts.
6. **Operation.** Match a failed request's `X-Request-ID` to the
   [server log](docs/install.md#request-failures) to check the cause,
   timing and transaction stage before retrying an edit. Rehearse first
   boot, account creation and recovery with `just install-check`.
   Verify production backups and rehearse any data transfer separately
   before considering a cutover.

See [design decisions](docs/design.md) for the working model. The schema
can describe a record before any command or endpoint supports it.

### Parked

Further dashboard views, native clients, automated document intake,
parts inventory, report design and integrations can wait for experience
with the API. An eventual vehicle history portfolio should come from the
records and evidence we already keep.

## Development

Use Git, just, Docker with Compose and Buildx, and Go with toolchain
selection and a C compiler for the race detector. The full gate also
requires [Node.js with npm and Chrome or Chromium](docs/install.md#development).
These tools run only during development and CI.

- `just version` builds the command and prints its identity as JSON.
  Between releases, local builds and published images use `git describe`
  for the [version](docs/install.md#choosing-an-image), such as `v1.2.3-4-g0123456`.
- `just test` starts PostgreSQL and runs the race-enabled tests, including
  [route coverage](docs/design.md#api-reference) and
  [archive coverage](docs/design.md#record-bindings).
- `just web-lint` checks JavaScript and CSS with ESLint and Stylelint.
- `just web-test` checks formatting, vehicle order, nearby stops and
  trip estimates directly in Node.
- `just preview-check` tests HEIC, JPEG orientation, PNG and multi-page PDF
  rendering in the isolated amd64 container.
- `just browser-check` exercises the workshop with a virtual passkey,
  a disposable profile and synthetic records on a local HTTPS test server.
  It runs axe-core on rendered pages and checks desktop and phone layouts.
  Run one workflow with `just browser-area` followed by `preferences`,
  `timeline`, `fillups`, `media` or `administration`.
- `just bindings` regenerates [store bindings](docs/design.md#record-bindings) from Go.
- `just openapi` refreshes [API schemas and permissions](docs/design.md#api-reference).
- `just ci` runs the full local and GitHub Actions gate.
- `just install-check` builds the image and exercises a disposable Compose
  install and restore. It also requires curl and OpenSSL.

Tests create and drop isolated databases. See the
[development setup](docs/install.md#development) before selecting a server.

## Publishing images

The repository owner can publish `ghcr.io/nugget/shadetree:latest` and its
`:preview-latest` companion between releases. From a clean, current `main`, run `just latest`. It checks the
GitHub CLI account, waits for CI and prints the commit and both image digests.
`just latest --dry-run` checks readiness without waiting or publishing.

Check the CLI account with `gh api user --jq .login` in the same shell.
It can differ from the Git signing identity. To publish from a browser,
sign in as the owner, open [Latest](https://github.com/nugget/shadetree/actions/workflows/latest.yml)
and choose **Run workflow** on `main`. Enter the full commit ID at the tip of `main`.

Neither path creates a Git tag or GitHub release. Merging a PR alone
publishes nothing. For formal releases only,
track `:release`. See [choosing an image](docs/install.md#choosing-an-image)
before changing a running archive.

## Release preparation

Before a release, the maintainer updates Git and Go on the release machine.
With Homebrew, run `brew update` and `brew upgrade git go`. Check
`git --version` and `GOTOOLCHAIN=local go version` to see the installed
tools. If Go has advanced, update the root `go.mod` and the matching
`golang` builder tag and digest in `Dockerfile` and `Dockerfile.preview` together. Run `just ci` and
merge those changes through a PR before tagging. Git follows the host
installation. The build and release commands never upgrade host software.

## License

Copyright 2026 Nugget McNett and Shadetree contributors.
Licensed under the [Apache License, Version 2.0](LICENSE).
The bundled Scalar API Reference uses the [MIT license](internal/api/scalar/LICENSE).
The browser also includes [exifr under the MIT license](internal/api/exifr/LICENSE).
The fillup map uses [MapLibre GL JS under the BSD 3-Clause license](internal/api/maplibre/LICENSE.txt)
and [OpenFreeMap](https://openfreemap.org/) © [OpenMapTiles](https://www.openmaptiles.org/)
with data from [OpenStreetMap](https://www.openstreetmap.org/copyright).
