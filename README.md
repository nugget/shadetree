# Shadetree

An open home for your garage.

Shadetree is a self-hosted vehicle and fleet manager for a home garage or a
small shop. It tracks what you own, what has been done to it, what it costs, and
what needs attention next. Your garage, your records, your infrastructure.

## Status

Pre-alpha. `shadetree import lubelogger` and `shadetree import roadtrip` load
vehicles and fuel history into PostgreSQL, and `shadetree serve` shows the
fleet and each vehicle's fuel log with MPG on a loopback address, without
sign-in. The current milestone is **M2 Production on a tailnet** in the
[roadmap](#roadmap).

## Scope

- **One garage per installation.** The garage's name, logo, and timezone are
  configuration. Shadetree is the project, not the shop.
- **A handful of people.** An admin, family, and shop staff each sign in with a
  local account, and records show who entered them.
- **The records a garage keeps:** vehicles, fuel fill-ups with MPG,
  service/repair/upgrade work with parts and attachments, and costs.
- **Phone first.** Fuel is logged at the pump and work in the shop, so every
  entry form has to work well on a phone.
- **Bring your history.** Import from [LubeLogger](https://github.com/hargata/lubelog)
  and [Road Trip MPG](https://darrensoft.ca/roadtrip/), then retire them.

## Roadmap

Each milestone is a usable slice that builds on the last. Build only the current
milestone.

- **M0 Reset.** Docs and agent guidance match this plan; repository
  housekeeping.
  *Done when* `just ci` passes and no doc presents parked work as a requirement.
- **M1 Fuel history (local).** Vehicles and fuel logs. A Road Trip CSV importer,
  a LubeLogger importer for vehicles and directly entered fuel, a fleet list,
  and a per-vehicle fuel log with MPG. Listens on localhost only, without
  sign-in.
  *Done when* per-vehicle fill counts, volume, and cost match the Road Trip
  export plus LubeLogger's directly entered fuel, and computed MPG matches Road
  Trip's on every full fill whose calculation uses only Road Trip fills with
  whole-number odometer readings.
- **M2 Production on a tailnet.** A container image published on version tags
  and a Portainer stack of Shadetree and its own PostgreSQL, which the host's
  Traefik serves over HTTPS only on its tailnet interface. The
  LubeLogger and Road Trip histories are imported into the production database,
  Road Trip fuel is re-imported on a schedule while Road Trip stays in use, and
  the database has verified nightly backups. There is still no sign-in, so there
  is no public route.
  *Done when* production shows the imported fleet over the tailnet, re-imports
  keep its fuel current, and one backup has been restored.
- **M3 Fuel goes live.** Local accounts and sessions, a public route through
  Traefik, and phone fuel entry. After a final fuel import, fuel is logged only
  in Shadetree.
  *Done when* two weeks of fills, including one away from home, exist only in
  Shadetree.
- **M4 Shop work, v0.1.** Work records with parts lines and attachments,
  LubeLogger and Road Trip maintenance import, phone work entry, a vehicle
  timeline, and cost totals. LubeLogger is then retired.
  *Done when* shop staff have logged a week of real jobs only in Shadetree and
  LubeLogger's address serves Shadetree.

After v0.1, pick by need: reminders by date or mileage, repeat-job templates, a
shop attention board, cost per mile, email reminders, a JSON API with tokens,
and Home Assistant MQTT discovery.

### Parked

Not planned until explicitly requested: multiple garages per installation, OIDC
or other single sign-on, TOTP and other second factors, inventory beyond what
M4 needs, track events, receipt import by email, AI extraction, native clients,
offline sync, a branding editor, federation between installations, and
multi-architecture or attested release images.

## Documentation

- [Design](docs/design.md): fixed decisions, data model, imports, security, and
  development practices.
- [Install](docs/install.md): the target deployment and what an operator needs.

## Development

With Git, [just](https://github.com/casey/just), Docker, a Go installation that
supports toolchain selection, cgo enabled on a
[Go race-detector-supported host](https://go.dev/doc/articles/race_detector), and
a working C compiler on non-macOS systems, run:

```sh
just ci
```

The gate pins the Go toolchain from `go.mod` and checks formatting, modules,
lint, race tests, vulnerabilities, and Linux builds. Development tools live in
their own modules, apart from the application. `just version` builds the command
and prints its build identity.

Integration tests need PostgreSQL 17. `just db-up` starts it in a Docker
container on `127.0.0.1:55432`, and `just test` and `just ci` run it first. Each
test creates and drops its own database. `just db-down` removes the container
and keeps its data; `just db-destroy` also deletes the data. Set
`SHADETREE_TEST_DATABASE_URL` to a URL beginning with lowercase `postgres://` or
`postgresql://` to test against another server; its role must be able to
create databases and roles.

`just image` builds the amd64 release image locally as `shadetree:dev`.
[deploy/compose.yaml](deploy/compose.yaml) is the example stack, which runs the
image published for a version tag.

## License

Copyright 2026 Nugget McNett and Shadetree contributors.
Licensed under the [Apache License, Version 2.0](LICENSE).
