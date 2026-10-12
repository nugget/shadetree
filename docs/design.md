# Evaluate Shadetree's design

Use this guide to decide whether Shadetree's direction fits your needs and to
understand the intended implementation boundaries.

The repository is at the design and bootstrap stage. It currently contains
documentation, an Apache-2.0 license, a `just ci` documentation gate, and a GitHub
Actions workflow. There is no executable service, schema, image, or client yet.
The sections below describe design direction and proposals; detailed choices
will be validated as each implementation layer arrives.

For the product experience, start with the [overview](overview.md). For
orchestration, storage, recovery, and updates, read the
[installation guide](install.md).

## Phase 1: public service foundation

The first executable milestone is a hardened, internet-facing service on the
production host. Its purpose is to prove secure access and reliable operations;
vehicle utility comes in the next layer. Both built-in authentication and
Authelia/OIDC are required in phase 1. Built-in authentication uses passwords
plus TOTP, with single-use recovery codes.

### Deliverables

| Area | Phase-1 scope |
| --- | --- |
| Service | One Go service and a versioned API, backed by PostgreSQL |
| Browser surface | Same-origin login, MFA enrollment and challenge, recovery-code use, an authenticated identity/status page, and logout |
| API proof | `GET /v1/me`, `GET /v1/garages`, and `GET /v1/garages/{id}`, with explicit membership checks |
| Administration | Privileged operator commands for provisioning owners/accounts, garages and memberships, linking verified OIDC identities, credential/factor recovery, account disabling, and session revocation |
| Database | Versioned migrations with separate migration-owner and runtime roles; only accounts, garages, credentials/MFA, memberships, sessions, and necessary authentication transaction/audit records |
| Runtime | Validated configuration, minimal liveness/readiness, structured redacted logs, graceful shutdown, bounded requests, and authentication throttling |
| Delivery | Versioned Linux amd64/arm64 OCI images, a hardened runtime, and a production Portainer deployment behind Traefik |
| Operations | Documented provisioning, backup and isolated restore, plus a controlled application update with an explicit rollback boundary |

There are no default credentials, open signup, or self-service password/factor
reset flows. Recovery-code login is included.
Provisioning and emergency recovery use privileged operator access to the
installation. Ordinary users do not receive that authority. Email alone never
links an OIDC identity to an existing account. Cookie-authenticated requests are
enough to prove the initial API; native-client token handoff and machine tokens
are separate work.

The application uses server-managed sessions for both sign-in methods. Local
password verification alone does not grant API access. Authelia's OIDC client
must use its
[`two_factor` authorization policy](https://www.authelia.com/configuration/identity-providers/openid-connect/clients/);
reverse-proxy access rules do not establish that OIDC policy. Generic OIDC support
requires a documented provider MFA policy for public installations.

The production target is one service instance on the existing Portainer host,
with public HTTPS through Traefik and private database connectivity. Either an
existing or a bundled PostgreSQL container can satisfy that deployment; building
a complete database appliance lifecycle is outside this phase. The host, domain,
deployment-repository destination, database endpoint, and OIDC client settings
must be established before deployment.

### Initial operator configuration

Keep the configuration surface small:

- Canonical public HTTPS URL, listening address, and explicitly trusted proxy
  addresses or CIDRs.
- Runtime PostgreSQL connection secret file. A separate one-shot migration
  command receives migration-owner credentials; the serving process does not.
- Enabled authentication mode: local, OIDC, or both. The phase-1 production
  acceptance run exercises both.
- OIDC issuer, client ID, and client-secret file when OIDC is enabled.
- A separately supplied key file for protecting local TOTP secrets.
- Bounded session lifetime policy and operational log level.

Missing required or invalid authentication/secret configuration fails before
serving.
Database connectivity and supported schema version determine readiness. Security
limits have reviewed defaults; tuning every internal constant is not an MVP
configuration requirement.

### Completion criteria

Phase 1 is complete only when these scenarios have been demonstrated:

1. **Fresh deployment:** validate configuration, migrate with the owner role,
   provision an owner and garage, serve the public domain over HTTPS, and deny
   anonymous access to protected APIs. The ordinary runtime role cannot change
   the schema; the application has no published host port.
2. **Authentication and permissions:** real Authelia sign-in and local password
   plus TOTP establish app sessions with the same membership enforcement.
   Enrollment requires a confirming code. Recovery codes work once and do not
   disable MFA. OTP/recovery replay, concurrent code reuse, wrong-garage access,
   CSRF attempts, expired sessions, and revoked sessions are rejected.
3. **Replacement and failure:** accounts, memberships, MFA state, and revocation
   survive container replacement. Required-secret or schema failures prevent
   readiness. A provider outage blocks external sign-in without enabling a weaker
   fallback or weakening configured local authentication.
4. **Recovery and update:** restore the database and required key material into
   an isolated deployment and verify authentication and garage access. Before
   reopening public access, invalidate restored sessions, pending authentication
   transactions, and old recovery codes; review account/membership changes since
   the backup. The restore procedure must not make consumed authentication codes
   reusable. Perform one controlled application update and verify its documented
   rollback limits; reverting an image does not undo a destructive migration.

The local `just ci` gate and GitHub CI must cover the code, real PostgreSQL,
negative authentication/authorization cases, concurrent code consumption,
migrations, and container startup under the promised runtime restrictions.
Passing the current documentation gate does not establish any of this behavior.

Vehicle CRUD, repair/fuel/service records, media, inventory, rich branding,
native clients, offline sync, federation, Home Assistant, OCR/LLM workers, MCP,
self-service invitations/email recovery, web administration, and machine tokens
are deferred. Their existing design direction remains intact.

## Next layer: vehicles

After the public service foundation, add creating, listing, viewing, updating,
and archiving vehicles within an authorized garage.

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
| Deployment | OCI container behind Traefik, deployed through a Portainer service repository |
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
  is no default password or anonymous access to protected records.
- Authenticate and authorize every protected API operation, with garage scope
  enforced in database access. An opaque ID is not an authorization check.
- Trust forwarded headers only from explicitly configured proxy addresses;
  network isolation alone is not proof that a header is trustworthy.
- Set HTTP header/read/write/idle timeouts, request deadlines, body and pagination
  limits, strict input validation, and bounded error responses. Use parameters
  for SQL values and allowlists for any dynamic SQL identifiers.
- Keep credentials, access tokens, connection strings, VINs, registration
  numbers, and request bodies out of routine logs. Keep operational logs distinct
  from access-controlled audit records of authentication, administrative actions,
  and later vehicle changes.
- Run the application container as a non-root user, with a read-only root
  filesystem, dropped capabilities, no privilege escalation, and only required
  writable storage.
- Publish no application or bundled database host port in the Portainer
  deployment. Attach the API to the private Traefik network and connect to
  PostgreSQL through a private database network or configured private endpoint.
  Supply secrets separately from committed configuration.
- Provide minimal liveness/readiness information without exposing configuration,
  and verify persistence, backup, and restore behavior for identity and
  authentication records in phase 1, then each later data layer.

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
- Self-service linking requires explicit authorization and proof of both
  identities; credential changes and unlinking require recent reauthentication.
  Phase 1 instead uses privileged operator provisioning and recovery with verified
  provider identities. Changes must not strand the last usable login or garage
  administrator.
- Garage access is granted explicitly. Provider login or reverse-proxy access
  alone does not grant permission to vehicle records. Shadetree enforces
  authorization on every API operation.
- A successful login establishes a Shadetree-managed session. Provider ID tokens
  prove identity during sign-in; they are not vehicle API bearer credentials.
- Phase-1 first-owner provisioning and account recovery use privileged operator
  commands. There is no default password, public registration, or self-service
  password/factor reset flow.

Where local passwords are used, use Argon2id with random salts and versioned
parameters through a reviewed cryptographic library, with login rate limits
and bounded password-hashing concurrency. See
[OWASP password storage guidance](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html).
Use generic login errors, a reviewed password policy, and throttling keyed to
both the account and trusted client address. Exact parameters and library choices
will be reviewed before implementation.

### Built-in MFA

Built-in accounts require a password plus TOTP or an unused recovery code.
Enrollment is pending until a valid code confirms the authenticator; incomplete
enrollment never grants access to protected APIs. Accepted TOTP codes cannot be
replayed, including concurrent attempts, as required by
[RFC 6238](https://www.rfc-editor.org/rfc/rfc6238.html).

Generate random recovery codes, store only their hashes, and consume them
atomically. A recovery code substitutes for TOTP for one login; it does not
disable MFA. TOTP seeds must remain recoverable for verification and are encrypted
with a separately supplied deployment key. Backups must preserve the key material
needed to restore them. Privileged credential/factor resets invalidate affected
sessions and superseded recovery material without creating password-only access.

### OIDC and sessions

Use Authorization Code with PKCE, transaction-bound state and nonce, exact
callback URLs, and validation of issuer, audience, signature, and expiry through
reviewed protocol libraries. Follow
[RFC 9700](https://www.rfc-editor.org/rfc/rfc9700.html). Provider login establishes
a Shadetree session, not an alternative authorization path.

Provider outages do not change the configured login policy or enable a fallback
password. In mixed mode, already configured local credentials remain usable.
Application sessions have bounded lifetimes and explicit revocation; provider
logout or account changes must not be assumed to revoke independent Shadetree
sessions automatically. Session lifetimes and provider revocation integration
need an explicit policy before release.

The phase-1 same-origin web surface uses server-managed sessions with Secure,
HttpOnly, SameSite cookies, rotation after sign-in, and CSRF protection. Native clients should use system-browser sign-in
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

1. Deliver the [public service foundation](#phase-1-public-service-foundation):
   both authentication paths, the minimal permission-checked API, and verified
   deployment/recovery/update operations.
2. Build and test garage-scoped vehicle records and authorized CRUD on that
   foundation.
3. Add the first useful fleet web and Apple client surfaces, with garage branding
   and shared theme foundations in the adaptive web UI.
4. Add maintenance, fuel, costs, reminders, and vehicle history in focused layers.
   Expose useful state through optional Home Assistant MQTT discovery as these
   features become available.
5. Design import/export, offline synchronization, and federation with explicit
   privacy, identity, conflict, and revocation rules.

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

Licensed under the [Apache License, Version 2.0](../LICENSE).
Apache-2.0 permits commercial use and proprietary derivatives while including
an explicit contributor patent grant. It fits an open platform that others can
host, integrate, and build clients for. See the license for its terms and notice
requirements. No contributions from the reference projects are copied here.

## Read next

- [Overview](overview.md) for the intended product experience.
- [Install and operate](install.md) for deployment readiness and plans.
- [Project README](../README.md) for repository entry points.
