# Working on Shadetree

These instructions apply throughout this repository. Follow the user's requested
scope and read existing code before making changes.

## Context and scope

- Start with [the documentation index](docs/README.md), then read the relevant
  [design](docs/design.md) and [operator](docs/install.md) contracts.
- Build one layer at a time. Phase 1 is an internet-facing service foundation:
  secure authentication, a minimal authorized API, and reliable operations.
  Vehicle workflows and richer clients follow that foundation.
- Built-in passwords plus TOTP/single-use recovery codes and external OIDC
  sign-in are both phase-1 requirements; Authelia is the first provider target.
- The project is at the bootstrap stage. Verify current source and checks before
  claiming a service, schema, authentication flow, container, or deployment works.
  Design requirements are not evidence of implemented behavior.
- Ask before changing an agreed architecture or expanding the requested layer.
  Do not introduce speculative frameworks, plugin systems, or future tables.

## Go and dependencies

- Prefer the standard library: `net/http`, `database/sql`, `log/slog`, and focused
  packages. Keep domain logic testable.
- Keep `main` limited to binding process inputs and exiting. Delegate the command
  lifecycle to `runme(ctx, stdout, stderr, args)`, which returns errors and routes
  all terminal output, including diagnostics, through injected writers. Tests
  drive `runme` without replacing process globals or exiting the test process.
  Inject stdin and other environment/filesystem/database/network dependencies
  explicitly as their consumers arrive; terminal writers alone do not intercept
  those operations.
- Discuss the concrete benefit and maintenance cost before adding a third-party
  dependency. Reviewed database drivers and authentication/cryptographic
  libraries are appropriate; do not implement cryptographic protocols yourself.
- Keep interfaces small and define them where they are consumed. Add abstractions
  for a demonstrated need; avoid catch-all utility packages and global state.
- Handle errors explicitly and wrap them with useful context using `%w` when
  callers need the cause. Handle cleanup errors deliberately; do not silently
  discard failures.
- Pass `context.Context` through request and storage operations; respect
  cancellation, deadlines, and resource limits. Close response bodies and SQL
  rows and check iteration errors.
- Use structured `slog` events with stable snake_case keys. Do not leave print
  debugging in committed code. Document exported contracts and package purpose.

## Security and persistence

These are implementation requirements as the relevant layers arrive:

- PostgreSQL is the sole server database. Keep parameterized SQL in storage and
  migration code; enforce invariants with constraints and transactions. Do not
  add SQLite compatibility or an ORM without an agreed change in direction.
- A garage is the access boundary. Authenticate and authorize every protected
  operation, including storage, worker, and integration paths. An opaque ID,
  provider login, or reverse-proxy approval is not an authorization check.
- Keep migration-owner credentials separate from the ordinary runtime role.
  Version migrations, preserve existing data, and state compatibility and
  rollback limits; reverting a container image does not undo a migration.
- Fail closed on invalid authentication, secret, or required configuration.
  Do not introduce default credentials, public signup, password-only MFA bypass,
  automatic email-based identity linking, or weaker provider-outage fallbacks.
- Both login methods establish Shadetree-managed sessions and use the same
  account/membership rules. Protect cookie-authenticated writes against CSRF;
  preserve explicit session expiry and revocation. Follow the design guide for
  OIDC validation, MFA enrollment, replay prevention, and privileged recovery.
- Bound HTTP work with timeouts, deadlines, body/pagination limits, validation,
  and authentication throttling. Trust forwarded headers only from configured
  proxies; Traefik's TLS termination does not replace application security.
- Keep secrets, tokens, connection strings, sensitive vehicle/location data, and
  request bodies out of routine logs. Supply secrets outside committed config;
  keep access-controlled audit records separate from operational logging.
- Preserve the planned non-root, read-only container runtime and private
  application/database connectivity. Site-specific Portainer/Traefik settings
  belong in the deployment repository.

## Checks and tests

- Use recipes in `justfile`; `just ci` is the full local gate and must pass before
  every push. Run focused recipes during development, then the complete gate.
  Do not rely on GitHub CI to find failures that can be caught locally.
- Keep local and GitHub gates equivalent. Pin Go and development-tool versions
  in module manifests; isolate tool dependencies from the application and keep
  module/format checks non-mutating. Avoid relying on globally installed linters.
- Write meaningful, preferably table-driven tests for changed behavior and
  regressions. Do not add tests that only restate implementation details.
  Run fresh Go tests with the race detector through the repository recipes.
- As authentication/storage arrive, test denial and wrong-garage cases, expired
  and revoked sessions, OTP/recovery replay and concurrent consumption, and real
  PostgreSQL constraints, transactions, and migrations. Add container checks
  when the runtime exists; do not claim CI covers future features.
- Keep action references immutable, workflow permissions minimal, secrets out of
  untrusted PR execution, and dependency updates explicit and reviewable.

## Change workflow

- Inspect the working tree and live branch/PR state first. Preserve unrelated
  user work. Use feature branches and focused PRs; never push directly to `main`.
- Make signed conventional commits (`feat:`, `fix:`, `docs:`, `refactor:`,
  `test:`, `chore:`) using the configured identity. Do not add co-author trailers.
- After green local validation, push and open a draft PR unless the user requests
  another publication state. Report actual validation and material limitations.
- Keep changes scoped; do not reformat unrelated code, leave TODO comments, or
  disable checks to make a change pass. Fix issues or file a concrete issue.
- Update affected existing guides when behavior or operator requirements change.
  Create additional documentation files only when requested. Keep the README
  short and put detailed operator/design guidance in the existing `docs/` guides.
