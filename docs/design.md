# Evaluate Shadetree's design

Use this guide to decide whether Shadetree's direction fits your needs and to
understand the intended implementation boundaries.

The repository is at the design and bootstrap stage. It contains documentation,
an Apache-2.0 license, a standard-library-only Go build-identity command, and a
shared local/GitHub CI gate. There is no running service, schema, image, or client
yet.
The sections below describe design direction and proposals; detailed choices
will be validated as each implementation layer arrives.

For the product experience, start with the [overview](overview.md). For
orchestration, storage, recovery, and updates, read the
[installation guide](install.md).

## First layer: vehicles

The first executable milestone is a secure Go service with a small JSON API and
versioned PostgreSQL migrations. It should support creating, listing, viewing,
updating, and archiving vehicles within an authorized garage.

The proposed foundation is intentionally small:

- A **garage** is the ownership and access boundary. Even a single-owner
  installation has a garage; vehicles are never unscoped global records.
- A **vehicle** has a durable opaque ID, garage ID, display name, optional
  make/model/year, optional VIN, optional registration and jurisdiction,
  creation/update timestamps, archive state, and a revision for detecting
  concurrent changes.
- A stable Shadetree account has explicit garage memberships. Local credentials
  and external login identities attach to that account; permissions and work
  attribution do not depend on the login method.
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
| Server database | PostgreSQL; proposed driver `github.com/jackc/pgx/v5/stdlib` |
| Schema changes | Embedded, ordered PostgreSQL migrations |
| Deployment | OCI container behind Traefik, deployed through the existing Portainer configuration repository |
| Clients | Adaptive web UI and native iOS/macOS clients consuming the same API |

Prefer the standard library wherever it is a good fit. A SQL driver and reviewed
authentication libraries are justified dependencies; a broad web framework or
ORM is not currently needed. New dependencies should solve a concrete problem
and have an understood maintenance cost.

PostgreSQL is the sole server database. A single backend lets us concentrate on
one set of migrations, constraints, transaction behavior, and integration tests.
Its concurrency and permission capabilities fit collaborative work and future
processing and analysis workers. The server database choice is independent of
local storage for future offline clients. No driver is installed in this
bootstrap.

Keep SQL inside storage and migration code. PostgreSQL migration and integration
tests must cover ownership checks, persistence, constraints, transactions, and
concurrent updates. Migration tooling remains an open choice: safe locking,
version tracking, and failure handling matter more than avoiding a small, useful
dependency.

Deployment options, durable storage, recovery, and database upgrade expectations
are covered in the [installation guide](install.md).

Use separate migration-owner and ordinary application roles. Future processing
workers can have narrowly granted access to assigned inputs and result tables;
analysis can use deliberately maintained views or scoped tools. Garage scope
must remain enforced on each access path, and canonical record changes must use
the same domain validation, transaction, and audit rules as the API. Design those
worker interfaces as their layers arrive.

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
- Run the application container as a non-root user, with a read-only root
  filesystem, dropped capabilities, no privilege escalation, and only required
  writable storage.
- Publish no application or bundled database host port in the Portainer
  deployment. Attach the API to the private Traefik network and connect to
  PostgreSQL through a private database network or configured private endpoint.
  Supply secrets separately from committed configuration.
- Provide minimal liveness/readiness information without exposing configuration,
  and verify persistence, backup, and restore behavior before calling a release
  ready for vehicle records.

Shadetree will support **built-in accounts and optional OpenID Connect (OIDC)
sign-in**. An installation can enable local sign-in, external sign-in, or both.
Built-in accounts allow a standalone installation; a generic OIDC integration
will support homelab identity providers, with
[Authelia](https://www.authelia.com/integration/openid-connect/introduction/) as
the first interoperability target. These are design requirements; no
authentication implementation or dependencies are installed yet.

Both login methods use the same account, membership, and session model:

- External identities are keyed by verified issuer and subject. Email and
  username are profile information, not account-linking keys. Authelia documents
  this distinction in its
  [claims guide](https://www.authelia.com/integration/openid-connect/openid-connect-1.0-claims/).
- Linking login methods requires explicit authorization and proof of both
  identities. Credential changes and unlinking require recent reauthentication;
  they must not strand the last usable login or garage administrator.
- Garage access is granted explicitly. Provider login or reverse-proxy access
  alone does not grant permission to vehicle records. Shadetree enforces
  authorization on every API operation.
- A successful login establishes a Shadetree-managed session. Provider ID tokens
  prove identity during sign-in; they are not vehicle API bearer credentials.
- First-owner provisioning and account recovery need explicit secure flows.
  There is no default password or open registration by default.

Where local passwords are used, use Argon2id with random salts and versioned
parameters through a reviewed cryptographic library, with login rate limits
and bounded password-hashing concurrency. See
[OWASP password storage guidance](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html).
Credential methods, additional authentication factors, provisioning, and
recovery details remain design decisions before implementation.

Provider outages do not change the configured login policy or enable a fallback
password. In mixed mode, already configured local credentials remain usable.
Application sessions have bounded lifetimes and explicit revocation; provider
logout or account changes must not be assumed to revoke independent Shadetree
sessions automatically. Session lifetimes and provider revocation integration
need an explicit policy before release.

A same-origin web UI can use server-managed sessions with Secure, HttpOnly
cookies and CSRF protection. Native clients should use system-browser sign-in
and Authorization Code with PKCE wherever OAuth is used, following
[RFC 8252](https://www.rfc-editor.org/rfc/rfc8252.html). The native-client
session/token handoff remains a separate design decision; supporting OIDC login
does not itself make Shadetree an OAuth authorization server. CORS will allow
only configured origins. We will use reviewed protocol libraries and will not
ship an unauthenticated API while designing these flows.

## Garage identity and web theming

Shadetree is the project and codebase name. The adaptive web UI should feel like
each garage's own workshop, with rich naming and branding choices that can be
configured without maintaining a fork. A personal garage and a larger workshop
should both have a useful default appearance and room for their own identity.

- Keep a stable garage ID separate from its editable display name, short name,
  tagline, and branding. Renaming or restyling a garage must preserve records,
  permissions, links, and integration identifiers.
- Support a garage branding profile with a logo or wordmark, icon, color palette,
  and optional imagery. Authorized garage administrators can preview and apply
  changes; uploaded brand assets use the platform's managed media and access
  rules.
- Build shared UI components around semantic theme tokens for colors,
  typography, spacing, and surfaces. Branding should be applied consistently
  through structured settings, with customization designed into the UI from
  its first layer.
- Carry the garage identity through phone, tablet, desktop, and workshop wall
  views while adapting layout, control size, and information density to the
  setting. Keep the selected garage recognizable when switching between garages.
- Separate garage branding from personal or shared-display preferences such as
  light/dark mode, larger text, and display density. Themes must preserve readable
  contrast, visible keyboard focus, and clear status labels; readiness, overdue
  service, and blocked work cannot depend on color alone.

Branding is garage-scoped presentation configuration, separate from ownership
and authorization. Design its detailed schema with the web UI layer while
preserving that distinction in the initial garage model.

## Home Assistant integration

Optional Home Assistant integration is part of the product direction. Start with
[MQTT device discovery](https://www.home-assistant.io/integrations/mqtt/#mqtt-discovery)
through an existing broker, publishing read-only state for explicitly selected
garages and vehicles. No MQTT client dependency or integration is installed yet.

A vehicle can appear as a Home Assistant device with related entities for
readiness, last recorded odometer or operating hours, next service date or
reading, overdue maintenance, active jobs, and work blockers. Garage entities
can summarize fleet readiness and outstanding work as those features arrive.
These are proposed entities, not live vehicle telemetry.

The integration should preserve the following boundaries:

- Use stable installation, garage, vehicle, and entity identifiers independent
  of display names, VINs, and registration numbers.
- Report publisher availability separately from vehicle readiness. Include
  observation/update times so recorded mileage and service estimates retain
  their meaning when the underlying readings are old or missing.
- Publish database-derived state after it is committed. Broker outages must not
  prevent core API operations; reconnecting refreshes current state.
- Handle Home Assistant restarts and discovery lifecycle changes, including
  removing retained discovery and state when an export is disabled or removed.
- Export only the vehicles and fields explicitly authorized for the integration.
  Use a dedicated broker identity with narrowly scoped topic permissions and
  certificate-verified TLS for network connections. Private media, documents,
  credentials, and precise location are not part of the default export.
- Keep the initial integration free of record-changing MQTT commands. Any later
  control path needs explicit authorization and the same validation and audit
  rules as the API.

A dedicated Home Assistant integration remains an option if richer setup or
workflows justify it. MQTT discovery is the initial interoperability target.

## Build one layer at a time

1. Finalize account provisioning, credential and session policies, PostgreSQL
   version and migration tooling, and the initial data/API contract.
2. Build and test the vehicle schema, migrations, authorized API, and hardened
   container against PostgreSQL.
3. Add the first usable web and Apple client surfaces, with garage branding
   and shared theme foundations in the adaptive web UI.
4. Add maintenance, fuel, costs, reminders, and vehicle history in focused layers.
   Expose useful state through optional Home Assistant MQTT discovery as these
   features become available.
5. Design import/export, offline synchronization, and federation with explicit
   privacy, identity, conflict, and revocation rules.

## Development and release direction

Install Git, [just](https://github.com/casey/just), and a Go installation that
supports toolchain selection. Run on a
[host supported by Go's race detector](https://go.dev/doc/articles/race_detector)
with cgo enabled (`CGO_ENABLED=1`); do not disable cgo for the local CI gate.
Non-macOS hosts also require a working C compiler; on Linux, use GCC or Clang.
Apple's Command Line Tools provide a compiler for cgo development on macOS.
Then run:

```sh
just ci
```

`go.mod` pins the exact Go toolchain for both local recipes and GitHub Actions.
The first run downloads that toolchain and the pinned development tools. The
application module currently uses only the standard library. Golangci-lint and
Go's govulncheck live in separate tool modules, so their dependency graphs cannot
change each other or the application. Run `just tools-tidy` after a deliberate
tool-version update; update tool versions rather than their transitive packages.

The current full gate checks:

- Required documents and whitespace in working changes, staged changes, and the
  latest commit.
- Formatting using the pinned toolchain's formatter, non-mutating module tidiness
  for all three modules, and downloaded-module integrity.
- Linter configuration, `go vet`, standard golangci checks, package/exported
  documentation, explicit error handling, HTTP/SQL resource use, and structured
  logging conventions.
- Fresh race-enabled tests and a coverage report in one pass, plus reachable
  vulnerability checks for both Linux production architectures against Go's
  vulnerability database.
- Pure-Go cross-builds for Linux amd64 and arm64. These production builds set
  `CGO_ENABLED=0`; the host's race-enabled test run still requires cgo.

GitHub runs exactly `just ci` in one bounded job, with read-only repository
permissions, immutable action references, disabled persisted Git credentials,
and dependency/build caching. Pull requests and pushes to `main` trigger the
full gate; feature pushes rely on their PR run to avoid duplicate work. Coverage
is saved as a GitHub artifact. Dependabot
proposes weekly application, tool-version, and action updates; tool transitive
packages are not independently upgraded.

Useful local recipes include `just fmt`, `just lint`, `just test`, `just vuln`,
`just build`, and `just version`. The bootstrap command accepts only `version`,
returning JSON with the development/module version, Go version, and available
source revision/dirty state. It has no serving, authentication, or database
behavior yet. Container and PostgreSQL integration checks arrive with those
implementations; the current gate does not claim to validate them.

Borrow the useful patterns from Thane, Spivot/OpenCaravan, and vanitykeygen:

- One local `just ci` gate that GitHub also runs; signed conventional commits,
  feature branches, and focused pull requests.
- Keep the exact supported Go toolchain, formatting/module checks, static
  analysis, and race tests as the baseline. Add real PostgreSQL integration tests
  with the database layer. Keep development tools out of application dependencies.
- Treat the OCI image as the deployment artifact. Test startup, health, version
  metadata, non-root execution, read-only operation, and durable storage.
- Add release tasks only when there is something to release. Validate before
  publishing, build Linux amd64/arm64 images, attach source/version/revision/license
  metadata and provenance/SBOMs, and keep prereleases out of the stable channel.
- Keep site-specific Traefik labels, secrets, networks, and volume bindings in
  the deployment repository.

Build and test recipes are present for the Go bootstrap. Container, database,
and release recipes will arrive with the layers they validate. There is no
deployment or release automation yet.

## License

Copyright 2026 Nugget McNett and Shadetree contributors.

Licensed under the [Apache License, Version 2.0](../LICENSE).
Apache-2.0 permits commercial use and proprietary derivatives while including
an explicit contributor patent grant. It fits an open platform that others can
host, integrate, and build clients for. See the license for its terms and notice
requirements. No contributions from the reference projects are copied here.

## Read next

- [Overview](overview.md) for the intended product experience.
- [Install and operate](install.md) for deployment readiness and plans.
- [Project README](../README.md) for repository entry points.
