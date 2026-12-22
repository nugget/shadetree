# Shadetree

Shadetree is a self-hosted archive for the vehicles in a home garage or
small shop. It should answer what happened, what it cost, what needs
attention next, and which records support each answer.

## Status

The rewrite runs an API with one PostgreSQL login. Database commands use
`SHADETREE_DATABASE_URL` and ignore inherited `PG*` variables. The API listens
on loopback by default. [Try a fresh Compose install](docs/install.md#fresh-compose-install)
with a local image and an empty volume.
[`shadetree start`](docs/install.md#local-fleet-api) applies pending
migrations before it listens. Use `shadetree user add` to create an
account and `shadetree token issue` to grant a client access. Any active
account can list the fleet. Administrators can also create, read and
replace vehicle profiles.
Use a fresh PostgreSQL 19 database. There is no importer or upgrade path
from earlier releases.

Go records cover
[vehicles and odometer readings](internal/vehicle/vehicle.go),
[fuel fills](internal/fuel/fill.go),
[measurements](internal/measurement/measurement.go) and
[media and attachments](internal/media/media.go). Only vehicle profiles
have API writes so far.

Keep existing installations on their published release and follow its
[operator instructions](docs/install.md).

## Scope

A single installation serves one fleet. People can share the work and
retain the original receipts, photographs and reports with its history.
The first client will enter records through an authenticated API, including
work transcribed from paperwork. It must be possible to correct a mistake,
retry an uncertain submission and find the evidence again.

## Roadmap

1. **Foundation.** Retain the build, PostgreSQL test infrastructure and
   quality checks. Keep the earlier application in Git history.
2. **Schema.** Start with an empty PostgreSQL 19 database. Prove the
   relationships, attribution and reporting queries with synthetic records.
3. **Go records.** Check types against the schema and round-trip real use
   cases through JSON and PostgreSQL.
4. **API.** Token authentication, fleet summaries and attributed vehicle
   writes work locally. Extend the same transaction and retry handling to
   odometer readings and the records that build a vehicle history.
5. **Operation.** Rehearse first boot, account creation and recovery with
   `just install-check`. Verify production backups and rehearse any data
   transfer separately before considering a cutover.

See [design decisions](docs/design.md) for the working model. The schema
can describe a record before any command or endpoint supports it.

### Parked

Browser and native clients, passkey enrollment, automated document intake,
parts inventory, report design and integrations can wait for experience
with the API. An eventual vehicle history portfolio should come from the
records and evidence we already keep.

## Development

Use Git, just, Docker with Compose and Buildx, and Go with toolchain
selection and a C compiler for the race detector.

- `just version` builds the command and prints its identity as JSON.
- `just test` starts PostgreSQL and runs the race-enabled tests.
- `just ci` runs the full local and GitHub Actions gate.
- `just install-check` builds the image and exercises a disposable Compose
  install and restore. It also requires curl and OpenSSL.

Tests create and drop isolated databases. See the
[development setup](docs/install.md#development) before selecting a server.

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
