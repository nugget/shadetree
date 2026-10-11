# Shadetree

An open home for your garage.

Shadetree is a self-hosted vehicle and fleet management platform for people who
take pride in keeping things in good order. From a daily driver to a working
fleet or a carefully restored collection, the aim is the same: know what you own,
what has been done, and what needs attention next.

Your garage, your records, your infrastructure. Independently operated garages
should eventually be able to connect through an open, explicitly authorized
federation model.

## Status

This repository is at the design and bootstrap stage. It contains the project
direction, Apache-2.0 license, and documentation checks. There is no executable
service, database schema, container image, web UI, or native client yet.

The architecture below is a proposal for discussion. We will build in small,
working layers and validate each layer before expanding the scope.

## First layer: vehicles

The first executable milestone is a secure Go service with a small JSON API and
versioned migrations for SQLite and PostgreSQL. It should support creating,
listing, viewing, updating, and archiving vehicles within an authorized garage.
Both databases must provide the same API behavior.

The proposed foundation is intentionally small:

- A **garage** is the ownership and access boundary. Even a single-owner
  installation has a garage; vehicles are never unscoped global records.
- A **vehicle** has a durable opaque ID, garage ID, display name, optional
  make/model/year, optional VIN, optional registration and jurisdiction,
  creation/update timestamps, archive state, and a revision for detecting
  concurrent changes.
- Authentication maps a verified identity to explicit garage access. The exact
  account and membership schema follows the authentication decision below.
- VINs are optional, and historic vehicles need not have a modern 17-character
  VIN. Registration is not a globally unique vehicle identity.
- Database constraints and transactions enforce relationships and invariants;
  validation also runs at the API boundary.

Service history, fuel, odometer readings, expenses, reminders, parts, documents,
and restoration work can become separate related tables as their layers arrive.
Measurements will preserve units and decimal precision; financial records will
avoid floating-point arithmetic. We will design these records when we build
them, rather than hide future features inside an unrestricted JSON column.

## Core technology proposal

| Area | Direction |
| --- | --- |
| Service | Go, a single service binary, and a versioned JSON API |
| HTTP | Standard-library `net/http` and `ServeMux` |
| Logging and configuration | `log/slog`, explicit validated configuration, and secret-file support |
| Database access | `database/sql`, parameterized SQL, and a narrow domain-specific store |
| SQLite | Proposed `modernc.org/sqlite`; driver choice remains open |
| PostgreSQL | Proposed `github.com/jackc/pgx/v5/stdlib` |
| Schema changes | Embedded, ordered SQL migrations with explicit dialect differences |
| Deployment | OCI container behind Traefik, deployed through the existing Portainer configuration repository |
| Clients | Adaptive web UI and native iOS/macOS clients consuming the same API |

Prefer the standard library wherever it is a good fit. SQL drivers and reviewed
authentication libraries are justified dependencies; a broad web framework or
ORM is not currently needed. New dependencies should solve a concrete problem
and have an understood maintenance cost.

`modernc.org/sqlite` avoids CGO and simplifies static Linux amd64/arm64 images,
but brings generated code and transitive dependencies. `mattn/go-sqlite3` uses
SQLite's C implementation and requires CGO and a C toolchain. We will choose
between these before adding a driver. No driver is installed in this bootstrap.

Keep SQL dialect differences inside storage and migration code. Both backends
need migration and integration tests, including ownership checks, persistence,
constraints, transactions, and concurrent updates. Migration tooling is still
an open choice: safe locking, version tracking, and failure handling matter more
than avoiding a small, useful dependency.

SQLite is intended for a single service instance using durable local storage.
Enable foreign keys on every connection, bound writer concurrency and busy
waiting, and use consistent backups. A WAL database must not be placed on a
shared network filesystem. PostgreSQL is the server backend for larger or
shared deployments. Off-host PostgreSQL connections must use certificate-verified
TLS.

## Security from the first executable layer

Traefik terminates HTTPS. Shadetree remains responsible for application security:

- Fail closed when authentication or required configuration is missing. There
  is no default password or anonymous vehicle access.
- Authenticate and authorize every vehicle operation, with garage scope enforced
  in database access. An opaque ID is not an authorization check.
- Trust forwarded headers only from explicitly configured proxy addresses;
  network isolation alone is not proof that a header is trustworthy.
- Set HTTP header/read/write/idle timeouts, request deadlines, body and pagination
  limits, strict input validation, and bounded error responses. Use parameters
  for SQL values and allowlists for any dynamic SQL identifiers.
- Keep credentials, access tokens, connection strings, VINs, registration
  numbers, and request bodies out of routine logs. Keep operational logs distinct
  from access-controlled audit records of vehicle changes.
- Run the container as a non-root user, with a read-only root filesystem, dropped
  capabilities, no privilege escalation, and only required writable storage.
- Publish no application or database host port in the Portainer deployment.
  Attach the API to the private Traefik network and, when using PostgreSQL, the
  database network. Supply secrets separately from committed configuration.
- Provide minimal liveness/readiness information without exposing configuration,
  and verify persistence, backup, and restore behavior before calling a release
  ready for vehicle records.

Authentication remains open for discussion before implementing the API. One
proposal is a self-hosted OpenID Connect provider, with reviewed protocol and
token-verification libraries. Map identities by issuer and subject, not email.
An installation must explicitly grant garage access; a successful identity
provider login is not automatically permission to view vehicles.

Future native clients should use Authorization Code with PKCE and the system
browser. A same-origin web UI can use server-managed sessions with Secure,
HttpOnly cookies and CSRF protection. CORS will allow only configured origins.
Standalone accounts remain an option to discuss if requiring an identity
provider makes a small home installation unnecessarily difficult. We will not
invent an OAuth protocol or ship an unauthenticated API while deciding.

## Build one layer at a time

1. Agree on authentication, the SQLite driver, and the initial data/API contract.
2. Build and test the vehicle schema, migrations, authorized API, and hardened
   container against both databases.
3. Add the first usable web and Apple client surfaces.
4. Add maintenance, fuel, costs, reminders, and vehicle history in focused layers.
5. Design import/export, offline synchronization, and federation with explicit
   privacy, identity, conflict, and revocation rules.

Longer term, Shadetree aims to cover the useful ground of
[Road Trip](https://darrensoft.ca/roadtrip/) and
[LubeLogger](https://github.com/hargata/lubelog), while retaining an open API and
independent hosting. Compatibility and migration tools will be separate work.
Federation does not mean making private garage records public.

## Development and release direction

For the current documentation bootstrap, install
[just](https://github.com/casey/just) and Git, then run:

```sh
just ci
```

This checks the required documents and whitespace in the working changes,
staged changes, and latest commit. GitHub Actions runs the same gate, with
read-only repository permissions and immutable action references. It does not
yet claim to build or test an application.

Borrow the useful patterns from Thane, Spivot/OpenCaravan, and vanitykeygen:

- One local `just ci` gate that GitHub also runs; signed conventional commits,
  feature branches, and focused pull requests.
- When code arrives: an exact supported Go toolchain, formatting and dependency
  consistency checks, static analysis, race-enabled tests, and both database
  integration suites. Keep development tools out of application dependencies.
- Treat the OCI image as the deployment artifact. Test startup, health, version
  metadata, non-root execution, read-only operation, and durable storage.
- Add release tasks only when there is something to release. Validate before
  publishing, build Linux amd64/arm64 images, attach source/version/revision/license
  metadata and provenance/SBOMs, and keep prereleases out of the stable channel.
- Keep site-specific Traefik labels, secrets, networks, and volume bindings in
  the deployment repository.

Build, test, container, and release recipes will be introduced with the layers
they validate. There is no deployment or release automation in this bootstrap.

## License

Copyright 2026 Nugget McNett and Shadetree contributors.

Licensed under the [Apache License, Version 2.0](LICENSE).
Apache-2.0 permits commercial use and proprietary derivatives while including
an explicit contributor patent grant. It fits an open platform that others can
host, integrate, and build clients for. See the license for its terms and notice
requirements. No contributions from the reference projects are copied here.
