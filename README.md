# Shadetree

Shadetree is a self-hosted vehicle archive for a home garage or small shop.
Open a vehicle on your phone, check when you last changed the oil, and
follow the work record back to the original invoice. At the pump, log a
fillup with the odometer reading and a photo of the receipt.

[![CI on main](https://github.com/nugget/shadetree/actions/workflows/ci.yml/badge.svg?branch=main&event=push)](https://github.com/nugget/shadetree/actions/workflows/ci.yml?query=branch%3Amain)
[![Latest release](https://img.shields.io/github/v/release/nugget/shadetree?sort=semver)](https://github.com/nugget/shadetree/releases/latest)
[![Apache 2.0 license](https://img.shields.io/github/license/nugget/shadetree)](LICENSE)

[Set up a workshop](#getting-started) · [Use the dashboard](docs/install.md#workshop-dashboard) · [v0.2.1 notes](docs/releases/v0.2.1.md) · [Fleet API](docs/design.md#fleet-api)

**Early development.** This README follows `main`.
The web UI first shipped in [v0.2.0](docs/releases/v0.2.0.md).
Check the [latest release](https://github.com/nugget/shadetree/releases/latest)
for what has shipped or [build from source](docs/install.md#fresh-compose-install)
to try the changes below.
Routes, request formats and the database schema can change between releases.

## Scope

One installation holds one shared fleet. Everyone you invite can read the
entire history and download the originals. [Viewers](docs/design.md#account-roles)
have read-only access to the archive. Members can add and correct records.
Administrators can also manage accounts and withdraw records. There are
no per-vehicle permissions.

By default, fleet access requires an account. With [guest access](docs/install.md#guest-access),
anyone who can connect to this Shadetree server can check current vehicle
status, follow activity and download original files without signing in.
Only enable it if you can share the entire fleet with that audience.

### What you can do in the browser

- **Record work as you go.** Members and administrators can use
  **Photo**, **Measure** and **Fillup** in the
  [header](docs/install.md#workshop-dashboard). Photograph worn pads
  and record their thickness on the same brake job. At the pump,
  **Photo** adds a receipt to the open fillup.
- **Check a vehicle.** Start with outstanding problems, open work and recent
  visits. The vehicle panel follows your light or dark theme and stays
  in place on **Fuel** and **Timeline**. The workshop accent frames
  the selected lamp. **Work** lights for work in progress. **Squawks**
  shows problem reports and driving restrictions.
  On a work record, the lamp covers only the reports linked to that visit.
  **Wheels** shows the installed set, when it went on and the mileage
  on its tires. Open a related service to see the original visit.
  Select the name in the vehicle banner to return to the overview.
- **Manage wheel sets.** Every vehicle starts with a set. Choose **Set up
  wheels** to fill in its layout. Choose [**Swap wheels**](docs/install.md#managing-wheel-sets)
  to switch from street to track wheels in one step. The outgoing set
  keeps its tires in storage. Replace the fronts or all the tires on
  either set. Choose two wheels, four, six with dual rears or a custom
  layout. Compare sizes and mileage in one table with a row per set.
  Retire a set when you sell it and keep its history.
- **Check running costs.** See recorded spending by currency and open the
  records behind it. The overview counts completed visits, fuel, registration
  and other expenses. **Fuel** shows how many times you filled up, what
  you spent and how many purchases lack a price or currency.
- **Identify a vehicle.** The garage name comes first. The model description
  shortens to fit the space available. Choose **Details** to look up
  the engine code, brake package or paint code. From there, choose
  [**Edit vehicle**](docs/install.md#editing-a-vehicle) to record factory
  details or pick a photo and color. Keep later changes with the work
  that made them.
- **Plan service.** A solid amber service lamp means work is due. An amber
  question mark flags incomplete history. On a new vehicle, the lamp stays
  dark while age and mileage are within the first interval.
  Select a [service lamp](docs/install.md#vehicle-history)
  to see the deadline, the visit that set it and how far apart earlier
  services were. **All services** lists every active reminder.
  Use **Look ahead** below the lamps to see what a 2,500-mile
  trip would bring due. Hide the sliders to browse the projected
  reminders. The license plate lights
  when registration renewal approaches, even before you set any service
  intervals. Select it to see the registration history.
- **Manage service intervals.** Choose a name and dashboard symbol in the
  [workshop catalog](docs/install.md#managing-service-schedules). Keep factory
  and owner intervals side by side on each vehicle. Check the next target
  and the visit that set it, or disable a rule while keeping its notes.
- **Start and complete work.** Open the vehicle’s [Work lamp](docs/install.md#vehicle-history)
  to add a work record or pick up where someone left off. If an oil change
  is due, choose **Add work record** on the Oil lamp to start with the
  service name filled in. Take a photo, choose a video from your library
  and attach a receipt in the same update. Each update shows who added it.
  Mark the services you performed, record the outgoing mileage and confirm
  the completion date. Only completed work counts toward reminders.
- **Take measurements.** Record the odometer, brake pad thickness,
  tire checks or brake fluid test results. Start from
  the vehicle for a spot check or from a job to keep the results with
  the work. **Measure** and **Fillup** start at the time you open
  them. Tap the pencil to correct it or record just the date.
  Tap **mi** or **km** beside a distance to match the display. Set
  a personal default for vehicles without an odometer unit. You can
  also add your own measurement types. Open a measurement in the
  vehicle timeline or job journal to correct a reading, date or note.
  The original photos and job links stay with the measurement.
- **Check tires.** Pressure, hardness and tread depth use the wheel
  positions saved for the vehicle. A motorcycle has front and rear
  readings. A dually has separate inner and outer rear readings on
  each side. Save the recommended cold pressures from the door jamb
  label or owner’s manual to see them in your gauge’s unit as you work.
- **Check DEF range.** Record a diesel exhaust fluid warning in
  **Measure**. Add the odometer from the same display to see the
  estimated limit. You can also attach a photo.
  **Look ahead** can then show whether a trip would reach the
  reported limit, even without a service schedule. The DEF lamp
  keeps the earlier reports when you record a refill.
- **Find the evidence.** [Filter the timeline](docs/install.md#vehicle-history)
  by year or record type. Open a shop visit to see the work, measurements,
  costs and attached files together. Choose [**Files**](docs/install.md#original-files)
  on the overview for scans attached directly to the vehicle.
  [Photo and PDF previews](docs/install.md#photo-and-pdf-previews)
  are optional. Original downloads work without them.
- **Record a stop.** [Log a fillup](docs/install.md#logging-a-fillup),
  check the trip distance and unit price, and attach photos. Resume an
  unfinished entry in the same browser. After a fuel stop, go straight
  back to the job or vehicle view you were using. Record a dated observation
  from **Logbook** or **Timeline**. Attach a scan from **Files**.
- **Share the workshop.** Administrators can [invite people](docs/install.md#managing-users),
  edit names, roles and profile pictures, and set the workshop name and
  artwork. Each person signs in with a passkey and can choose their own
  vehicle order, appearance, date format and 12- or 24-hour clock.

### Where you still need the API

Use the [interactive API reference](docs/install.md#interactive-api-reference)
to create vehicles, correct job dates and costs, and file squawks.
You can plan a track weekend before choosing the cars, then
record which cars and trailers went. The same event appears in each
listed vehicle's timeline. Use the API to see attendance, venue and
vehicle-specific notes. Find each vehicle's readings during the weekend
and keep any start and finish readings the original log identified.
You can flag reconstructed readings so they stay out of mileage calculations.
Use the API for corrections to individual rims, starting tire mileage,
individual wheel rotations, tire corrections, registrations,
road trips, oil analysis panels and expenses. Use it to add a missed
reading to a saved measurement or change a reading’s position or links.
You can send requests from the reference in your browser. Writes
change your actual archive.

Uploading an export keeps the file intact. Shadetree has no automatic
importer. If you already have years of records, plan how you will enter
them before moving your archive.

## Getting started

To run the web UI you need PostgreSQL 19, a stable HTTPS hostname, a
reverse proxy and a browser with passkeys. The [local Compose setup](docs/install.md#fresh-compose-install)
provides PostgreSQL and builds Linux amd64 and arm64 images. You supply HTTPS.
The API also works on loopback without enabling browser sign-in.

1. [Start a persistent archive](docs/install.md#fresh-compose-install)
   and create the first administrator. Use a fresh database for a new
   installation.
2. [Configure HTTPS](docs/install.md#https-reverse-proxy), set
   `SHADETREE_WEB_ORIGIN` and [enroll your first passkey](docs/install.md#browser-sign-in).
3. [Create your first vehicle](docs/install.md#first-vehicle) in the API
   explorer. Return to the dashboard, select the vehicle and choose
   **Logbook → Add logbook entry**.

**Already running Shadetree?** [Back up and check the upgrade instructions](docs/install.md#upgrading-a-rewrite-database)
before changing images. All v0.0.x builds use a
[separate database and file store](docs/install.md#existing-installations).
There is no in-place upgrade from that application.

## Roadmap

The current milestone is a usable workshop in the browser. The vehicle
dashboard, profile editor, wheel sets, service catalog, schedules, timeline,
work records, journal, measurements, file viewer and fillup form use
the same records as API clients. The shared header brings photo,
measurement and fillup entry to the rest of the workshop.
Day-to-day use in the garage will guide which entry forms come next.
Every workflow needs to preserve the original evidence, allow corrections
and let you retry a save if the connection drops.

For operators, the priority is recovery. You can [trace a failed request](docs/install.md#request-failures)
from its `X-Request-ID` to the server log. Rehearse a restore from your own
backup before moving an archive.

### Parked

A dashboard editor, native clients, automated document intake,
parts inventory, report design and integrations can wait for experience
with the current workflows. An eventual vehicle history portfolio should
come from the records and evidence we already keep.

## Development

Use [`just dev`](docs/install.md#iterate-on-the-ui) to try uncommitted
changes behind Traefik with local PostgreSQL. Run `just dev-clone` to
replace local data with a copy of an existing workshop and exercise
the checkout’s migrations. Give the copy its own name and accent color
to distinguish it from production. Neither command publishes images.

See the [development setup](docs/install.md#development) and
[design decisions](docs/design.md#fixed-decisions). Run `just ci` for
the full gate, including PostgreSQL, browser and preview tests.
`just install-check` [rehearses installation and restore](docs/install.md#rehearse-installation-and-restore)
with disposable data and removes all three test projects.

The [release checklist](docs/release-checklist.md) covers release notes,
verification and publication. [Choosing an image](docs/install.md#choosing-an-image)
explains the difference between `:release`, `:latest` and a pinned build.

## License

Copyright 2026 Nugget McNett and Shadetree contributors.
Licensed under the [Apache License, Version 2.0](LICENSE).
The bundled Scalar API Reference uses the [MIT license](internal/api/scalar/LICENSE).
The browser also includes [exifr under the MIT license](internal/api/exifr/LICENSE).
The fillup map uses [MapLibre GL JS under the BSD 3-Clause license](internal/api/maplibre/LICENSE.txt)
and [OpenFreeMap](https://openfreemap.org/) © [OpenMapTiles](https://www.openmaptiles.org/)
with data from [OpenStreetMap](https://www.openstreetmap.org/copyright).
