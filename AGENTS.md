# Working on Shadetree

These instructions apply throughout this repository. Follow the user's requested
scope and read existing code before making changes.

## Context and scope

- Read the [README](README.md) first. Its Scope, Roadmap, and Parked sections are
  the plan of record. Then read [docs/design.md](docs/design.md) for fixed
  decisions and [docs/install.md](docs/install.md) for operator requirements.
- This is a sole-developer open-source project: prototype, use, then iterate.
  Build only the current milestone. Do not build Parked items, speculative
  frameworks, plugin systems, or tables for features that do not exist yet
  unless the user asks.
- Verify current source and checks before claiming something works. Design text
  is not evidence of implemented behavior.
- Ask before changing a fixed decision or expanding a milestone. When a smaller
  choice is ambiguous, make a reasonable one and say why.

## Go and dependencies

- Prefer the standard library: `net/http` with `ServeMux`, `html/template`,
  `log/slog`, `embed`, and focused packages. Keep domain logic testable.
- Keep `main` limited to binding process inputs and exiting. Delegate the command
  lifecycle to `runme(ctx, stdout, stderr, args, getenv)`, which returns errors
  and routes all terminal output through injected writers. Tests drive `runme`
  without replacing process globals or exiting the test process. Inject
  environment, filesystem, clock, database, and network dependencies explicitly
  as their consumers arrive.
- Pre-approved dependencies: `github.com/jackc/pgx/v5` and `golang.org/x/crypto`
  for Argon2id. Discuss any other third-party dependency, its benefit, and its
  maintenance cost first. Do not implement cryptographic primitives yourself.
- Keep interfaces small and define them where they are consumed. Avoid catch-all
  utility packages and global state.
- Handle errors explicitly and wrap them with useful context using `%w`. Handle
  cleanup errors deliberately; never silently discard failures.
- Pass `context.Context` through request and storage operations. Close response
  bodies and rows, and check iteration errors.
- Preserve the caller's cancellation and deadlines. Do not replace an available
  context with `context.Background()`; detached cleanup needs a deliberate,
  bounded lifetime. Keep HTTP handlers thin and bound their database work as
  well as socket reads and writes.
- Use structured `slog` events with stable snake_case keys. Do not leave print
  debugging in committed code. Document exported identifiers and package purpose.

## Documentation

- Treat GoDoc as an interface: a reader should be able to use a package correctly
  without reading its implementation. Document exported symbols with complete
  sentences starting with their names, and each library package with
  `Package name ...`.
- Describe contracts, not signatures: units, ordering, valid inputs, zero and nil
  behavior, ownership and cleanup, errors, and concurrency guarantees where they
  matter. Distinguish implemented behavior from future requirements.
- Use `[Identifier]` links for related Go symbols and GoDoc headings for longer
  package documentation. Add runnable `Example*` tests for primary usage patterns
  where they help explain the contract; keep data synthetic and output stable.
- Comment unexported code when its rationale is not evident. Explain why a
  constraint, retained field, or unusual implementation is necessary; do not
  restate obvious code or add comments solely to fill space.
- Update affected GoDoc, README, operator documentation, and agent guidance in
  the same PR as the behavior they describe. Linters check documentation's
  presence and structure; review must still check its accuracy and usefulness.

## Data and security

- PostgreSQL is the only database. Keep parameterized SQL in storage and
  migration code, and enforce invariants with constraints and transactions. Do
  not add an ORM or SQLite compatibility.
- Follow the data and import rules in docs/design.md: integer cents, explicit
  units, `import_source` on imported rows, soft deletes for user deletions, and,
  from M3, nullable `created_by`/`updated_by`.
- Migrations are forward-only and preserve existing data; reverting a container
  image does not undo one. Until the first deployment, `0001` may be edited in
  place.
- Fail closed on missing or invalid configuration and secrets. No default
  credentials and no public signup.
- Accounts arrive in M3 and are local only, as described in docs/design.md.
  From then on every non-public route requires a session, and admin actions check
  the admin flag. An opaque ID is not an authorization check. Before M3 there is
  no sign-in, so a deployment is reachable only on a tailnet, and `serve`
  listens on loopback unless a public URL pins it to one hostname behind a
  tailnet-only proxy.
- Bound HTTP work with timeouts, body limits, and validation. Trust forwarded
  headers only from configured proxies.
- Keep secrets, session tokens, connection strings, VINs, plates, locations, and
  request bodies out of logs.
- Never commit real LubeLogger or Road Trip exports, receipts, photos, VINs,
  plates, or location data. Test fixtures are synthetic.
- The repository ships only an example deployment stack with placeholders.
  Site-specific Portainer, Traefik, and backup settings live in a private
  deployment repository.

## Checks and tests

- Use the recipes in `justfile`. `just ci` is the full local gate and must pass
  before every push. Do not rely on GitHub CI to find what can be caught locally.
- Keep the local and GitHub gates equivalent. Pin Go and tool versions in module
  manifests, and keep tool dependencies out of the application module.
- `just lint` enforces GoDoc and error, context, resource, security, and structured
  logging checks through the pinned golangci-lint configuration. Do not add
  blanket exclusions for tests or existing code. A necessary `nolint` must name
  the specific linter and explain why the finding is safe to suppress.
- Write meaningful, preferably table-driven tests for changed behavior. Run tests
  with the race detector through the recipes.
- As layers arrive, cover real PostgreSQL migrations and constraints, importer
  results on synthetic fixtures (a second run gives the same result), anonymous
  and non-admin denial, CSRF, and expired or revoked sessions.
- Keep action references pinned to commit SHAs, workflow permissions minimal, and
  secrets out of untrusted pull request runs.

## Change workflow

- Inspect the working tree and live branch/PR state first. Preserve unrelated
  user work. Use feature branches and focused PRs; never push directly to `main`.
- Make signed conventional commits (`feat:`, `fix:`, `docs:`, `refactor:`,
  `test:`, `chore:`) using your agent identity from global git configuration.
  Never set a repository-local git identity. Do not add co-author trailers.
- After green local validation, push and open a draft PR unless the user asks
  otherwise. Report actual validation and material limitations.
- Keep changes scoped. Do not reformat unrelated code, leave TODO comments, or
  disable checks to make a change pass. Fix issues or file a concrete issue.
- Update the README roadmap and affected docs when scope, behavior, or operator
  requirements change. Create new documentation files only when asked.
- When addressing review feedback, fix valid findings, reply with the commit and
  explanation, resolve addressed threads, and recheck live review state. Keep
  the PR description and validation claims accurate as the change evolves.
