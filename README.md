# Shadetree

An open home for your garage.

Shadetree is a self-hosted vehicle and fleet manager for a home garage or a
small shop. It tracks what you own, what has been done to it, what it costs, and
what needs attention next. Your garage, your records, your infrastructure.

## Status

Pre-alpha. `shadetree import roadtrip` loads Road Trip's fuel history into
the vehicles entered in Shadetree, `shadetree import lubelogger` loads
LubeLogger's vehicles and fuel, and `shadetree serve` shows a
signed-in browser the fleet and each vehicle's records: its work records,
registrations, and fuel log with MPG, and each file of paperwork beside
what readers made of it. A person sets their password through a single-use
link that `shadetree user add` or `user reset` prints, and an
administrator names the site and gives it a logo on its settings page. A
JSON API, under `/api/v1/`, answers clients that present an API token,
which `shadetree token create` issues. It reads, writes, and deletes
vehicles, work records, and registrations, recording who changed what. It
also stores files, such as scanned invoices and photos, and
attaches each one to the vehicles, work records, and registrations it
belongs to, and keeps what readers made of each file, such as its OCR text
or a model's draft, beside it. The example stack backs the files up each
night with the database. The
[api package](internal/api/api.go) describes the server, and each resource
has a package beside it. Pointed at paperless-ngx, `shadetree serve` also
keeps its own copy of your paperwork: every 15 minutes it copies the
original and OCR text of each document that carries a tag you choose into
its file store. Nothing reads those documents yet. The database holds a
prototype schema for the whole MVP object model, including maintenance
schedules that nothing reads or writes yet. The current milestone is **M3
Records by hand** in the [roadmap](#roadmap).

## Scope

- **One garage per installation.** An administrator sets the garage's name
  and logo in the browser, and its timezone is configuration. Shadetree is
  the project, not the shop.
- **A handful of people.** An admin, family, and shop staff each sign in with a
  local account, and records show who entered them.
- **The records a garage keeps:** vehicles, fuel fill-ups with MPG,
  registrations and renewals, maintenance schedules, service/repair/upgrade
  work with parts and attachments, and costs.
- **Phone first.** Fuel is logged at the pump and work in the shop, so every
  entry form has to work well on a phone.
- **Bring your history.** Enter each vehicle once, then import fuel from
  [LubeLogger](https://github.com/hargata/lubelog) and
  [Road Trip MPG](https://darrensoft.ca/roadtrip/) and retire them. Work
  history comes from the paper trail: Shadetree reads scanned invoices and
  receipts, and a person checks every record it drafts.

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
- **M2 API in production.** The schema drives the API, and the API drives the
  web UI, so the data comes first: a prototype schema for vehicles, fuel,
  registrations, job types with per-vehicle schedules, worklists, work
  records, attachments, and a change history. Then tooling that builds, signs,
  and deploys the stack to production in one painless step, since that will
  happen constantly; local users with API tokens; a JSON API over the schema
  behind Traefik's HTTPS; and verified nightly backups. The first clients are
  curl, scripts, and other HTTP clients.
  *Done when* a deploy is one command, a client with a token reads and writes
  records through the production API, and one backup has been restored.
- **M3 Records by hand.** One vehicle's history is built by hand through the
  API, from its paperwork, to learn what its records need before a model
  drafts them. Scanned invoices, registration papers, and photos attach to
  the vehicles, work records, and registrations they belong to, each file
  stored once under its SHA-256 and backed up with the database.
  Registrations get API routes. Each file keeps its readings, from
  paperless-ngx's OCR text to a model's draft, with what produced them, so a
  better model can read it again and the two can be compared. Browser
  sign-in arrives, with plain pages that show each record beside its
  paperwork and readings, so a person can check them, and a settings page
  where an administrator names the site and gives it a logo.
  *Done when* one vehicle's work records and registrations are in
  production, each with the paperwork it came from attached, and a
  signed-in browser shows each one beside its paperwork.
- **M4 Document intake.** Work history comes from the paper trail: shop
  invoices, receipts, and registration papers, most already scanned into
  [paperless-ngx](https://docs.paperless-ngx.com/). A scanner copies the
  relevant documents into Shadetree's own file store, which is backed up with
  the database. A vision model drafts each document's records, and Shadetree
  checks the draft's arithmetic and matches its vehicle by VIN. The model is
  reached through an OpenAI-compatible API, such as a local vLLM server's, or
  through Anthropic's. Plain review pages show each draft beside its scan,
  and a person accepts, edits, or dismisses it. LubeLogger's and Road Trip's
  maintenance entries become a checklist of visits to find paper for, not an
  import.
  *Done when* one vehicle's documents in paperless-ngx are all reviewed in
  production, and its work records account for every LubeLogger and Road Trip
  maintenance entry it has.
- **M5 Web UI, v0.1.** Pages built on the API: phone fuel and work entry with
  photos, a vehicle timeline, schedules and pick lists, registration renewals,
  and cost totals. Road Trip fuel keeps arriving through its importer until
  phone entry can replace it. Then fuel cuts over from Road Trip and
  LubeLogger after a final import, and both are retired.
  *Done when* two weeks of fills and a week of real shop jobs exist only in
  Shadetree, and LubeLogger's address serves Shadetree.

After v0.1, pick by need: a shop attention board, cost per mile, email
reminders, and Home Assistant MQTT discovery.

### Parked

Not planned until explicitly requested: multiple garages per installation, OIDC
or other single sign-on, TOTP and other second factors, inventory beyond what
M5 needs, track events, receipt import by email, native clients, offline sync,
branding beyond a name and a logo, federation between installations, and
multi-architecture release images.

## Documentation

- [Design](docs/design.md): fixed decisions, data model, imports, document
  intake, security, and development practices.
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
lint, race tests, vulnerabilities, Linux builds, the release image, and the
example stack.
Development tools live in their own modules, apart from the application. `just
version` builds the command and prints its build identity: `git describe`'s
version, the commit and branch, the build's time and `user@host`, and the Go
version and platform. `just image` builds the release image into the local
Docker as `shadetree:dev`, stamped the same way and labeled with the OCI image
annotations.

Integration tests need PostgreSQL 19. `just db-up` starts it in a Docker
container on `127.0.0.1:55432`, and `just test` and `just ci` run it first. Each
test creates and drops its own database. `just db-down` removes the container
and keeps its data; `just db-destroy` also deletes the data. The data volume's
name carries the major version, so a PostgreSQL upgrade starts with an empty
volume and leaves the old one for `docker volume rm`. Set
`SHADETREE_TEST_DATABASE_URL` to a URL beginning with lowercase `postgres://` or
`postgresql://` to test against another server; its role must be able to
create databases and roles.

Releases are cut by the maintainer with `just release` from their own checkout
of a clean `main` whose CI has passed. It signs a version tag with their git
signing key and pushes it, and GitHub Actions then builds, attests, and
publishes an immutable release, and moves the `:release` image tag to it.
`just release --dry-run` runs the checks only.
[design.md](docs/design.md#development-and-ci) describes the release path and
the repository settings it relies on. The example production stack in
[`deploy/compose.yaml`](deploy/compose.yaml) runs `:release`, so a release
deploys itself, and it backs up the database and the stored files each
night. `just verify-release vX.Y.Z` checks one release by hand and prints its
digest, for a stack that pins it. `just backup-check FILE` restores one
backup into a throwaway database and checks the stored files it names. See
[install.md](docs/install.md).

## Release preparation

Before a release, the maintainer updates Git and Go on the release machine.
With Homebrew, run `brew update` and `brew upgrade git go`. Check
`git --version` and `GOTOOLCHAIN=local go version` to see the installed
tools. If Go has advanced, update the root `go.mod` and the matching
`golang` builder tag and digest in `Dockerfile` together. Run `just ci` and
merge those changes through a PR before tagging. Git follows the host
installation. The build and release commands never upgrade host software.

## License

Copyright 2026 Nugget McNett and Shadetree contributors.
Licensed under the [Apache License, Version 2.0](LICENSE).
