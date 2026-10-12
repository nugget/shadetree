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

An appliance deployment can bundle separate Shadetree and private PostgreSQL
containers in one orchestrated stack. Connecting to an existing PostgreSQL
server should also be supported. Database and managed media storage must survive
container replacement; off-host PostgreSQL connections must use
certificate-verified TLS.

The deployment layer must pin a supported PostgreSQL major version and tested
container images, provide controlled updates, and verify backup and restore.
Major-version upgrades require explicit data migration, as described in the
[PostgreSQL upgrade guide](https://www.postgresql.org/docs/current/upgrading.html).
As media features arrive, recovery must restore database records and their
managed files together. The appliance packaging and lifecycle tasks will be
built with the deployment layer.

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
  consistency checks, static analysis, race-enabled tests, and PostgreSQL
  integration tests. Keep development tools out of application dependencies.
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
