# Working on Shadetree

These instructions apply throughout this repository. Follow the user's requested
scope and read existing code before making changes.

## Context and scope

- Read the [README](README.md) first. Its Scope, Roadmap, and Parked sections are
  the plan of record. Then read [docs/design.md](docs/design.md) for fixed
  decisions and [docs/install.md](docs/install.md) for operator requirements.
- This is a sole-developer open-source project: prototype, use, then iterate.
  Build only the current milestone. Do not build Parked items, speculative
  frameworks, or plugin systems unless the user asks. The prototype schema
  maps the MVP object model ahead of the code on purpose; add tables beyond it
  only when the user asks.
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
- Comment why, not how. Say what a thing is for and why it works the way it
  does; don't list fields, JSON keys, or steps that the types and code already
  show. Link the type that holds the details, such as `[vehicle.Vehicle]`,
  instead of restating them.
- Use `[Identifier]` links for related Go symbols and GoDoc headings for longer
  package documentation. Add runnable `Example*` tests for primary usage patterns
  where they help explain the contract; keep data synthetic and output stable.
- Comment unexported code when its rationale is not evident. Explain why a
  constraint, retained field, or unusual implementation is necessary; do not
  restate obvious code or add comments solely to fill space.
- Update affected GoDoc, README, operator documentation, and agent guidance in
  the same PR as the behavior they describe. Linters check documentation's
  presence and structure; review must still check its accuracy and usefulness.

## Writing style

These rules apply to everything written for this repository: docs, GoDoc,
commit messages, pull requests, issues, and release notes.

- Write forthright, straightforward prose in the inverted-pyramid style. Lead
  with what matters most to the reader: what changed, what they can now do, or
  what they must do. The first sentence or two must stand on their own; the
  rest follows in decreasing importance.
- Say plainly what works, what does not yet, and what something costs or
  risks. No hype or marketing words, no hedging, and no filler.
- Prefer short sentences, plain words, the active voice, and concrete
  specifics: commands, paths, routes, versions, and numbers.
- Release notes are for the person deploying or upgrading, not a changelog.
  Lead with what the release lets them do, then how to deploy it, then what
  is in it, most important first, then what does not work yet. The generated
  change list comes last and holds the rest.

## Data and security

- PostgreSQL is the only database. Keep parameterized SQL in storage and
  migration code, and use transactions for changes that span rows. Do not add
  an ORM or SQLite compatibility.
- Keep the prototype schema simple and easy to change: foreign keys to parent
  rows, `NOT NULL` on what every row needs, `UNIQUE` where imports, tokens,
  pairings, and documents need it, and JSONB for shapes still settling.
  Validate values in Go. Do not add `CHECK` constraints, triggers, or
  database-enforced business rules while the schema is a prototype.
- Give every value its true type in Go and in the schema: dates as dates,
  exact decimals as scaled integer types that implement their own SQL and
  JSON methods, and money as integer cents. Never hold a date or a number in
  a string.
- Each kind of record has its own package, which the store imports and never
  the reverse. API bodies are that package's types as JSON, with no
  per-endpoint structs. A record's Fields and stored types get no encoding,
  scanning, String, or LogValue methods: Fields is embedded, so its methods
  would be promoted. `TestRecordTypes` checks this, and
  `TestRecordsMatchSchema` checks each type against its table.
- Never pass a record, or a map holding one, as a SQL argument. pgx describes
  an argument it can't encode with `%#v`, which would put a VIN in a logged
  error; marshal the record and pass the text.
- Follow the data and import rules in docs/design.md: integer cents, explicit
  units, `import_source` on rows an importer replaces, soft deletes for user
  deletions, nullable `created_by`/`updated_by`, and writers that set
  `updated_at`. Intake records where a document came from in its own
  columns, such as `paperless_id`, never in `import_source`.
- Migrations are forward-only and preserve existing data; reverting a container
  image does not undo one. Until the first deployment, `0001` may be edited in
  place.
- Fail closed on missing or invalid configuration and secrets. No default
  credentials and no public signup.
- Accounts and API tokens are local only, as described in docs/design.md.
  Every API route requires a valid token, and admin actions check the admin
  flag. Any valid token has full access for now. An opaque ID is not an
  authorization check. Every page but sign-in, sign-out, the password form,
  the stylesheets, the logo, and the health check needs a signed-in
  browser; the web package's gate denies by default, so a new page needs no
  opt-in. The API's own listener never serves pages.
- Bound HTTP work with timeouts, body limits, and validation. Trust forwarded
  headers only from configured proxies.
- Keep secrets, session tokens, connection strings, VINs, plates, locations,
  request bodies, and documents' text, titles, and file names out of logs.
- Never commit real LubeLogger or Road Trip exports, receipts, photos, VINs,
  plates, location data, or documents' text, titles, or file names. Test
  fixtures are synthetic.
- `deploy/compose.yaml` is the example production stack. Operators deploy it
  from this repository or from a copy in their own, which changes only when
  they copy a change into it. It holds no site-specific values: image
  digests, passwords, hostnames, host paths, and other site settings are
  Portainer stack environment variables, and real ones are never committed.

## Checks and tests

- Use the recipes in `justfile`. `just ci` is the full local gate and must pass
  before every push. Do not rely on GitHub CI to find what can be caught locally.
- Keep the local and GitHub gates equivalent. Pin Go and tool versions in module
  manifests, and keep tool dependencies out of the application module.
- `just lint` enforces GoDoc and error, context, resource, security, and structured
  logging checks through the pinned golangci-lint configuration. Do not add
  blanket exclusions for tests or existing code. A necessary `nolint` must name
  the specific linter and explain why the finding is safe to suppress.
- Keep every Go file, tests included, to 500 lines or fewer; `just lint`
  enforces it with revive's `file-length-limit`. When a file nears the limit,
  split it by concern instead of raising the limit.
- Write meaningful, preferably table-driven tests for changed behavior. Run tests
  with the race detector through the recipes.
- As layers arrive, cover real PostgreSQL migrations and constraints, importer
  and scanner results on synthetic fixtures (a second run or pass gives the
  same result), anonymous and non-admin denial, expired or revoked tokens and
  sessions, and CSRF.
- Keep action references pinned to commit SHAs, workflow permissions minimal, and
  secrets out of untrusted pull request runs.

## Change workflow

- Inspect the working tree and live branch/PR state first. Preserve unrelated
  user work. Use feature branches and focused PRs; never push directly to `main`.
- Make signed conventional commits (`feat:`, `fix:`, `docs:`, `refactor:`,
  `test:`, `chore:`) using your agent identity from global git configuration.
  Never set a repository-local git identity. Do not add co-author trailers.
- Never create or push `v*` tags, run `just release`, or deploy. Releases and
  deploys are the maintainer's, from their own checkout with their own keys.
- After green local validation, push and open a draft PR unless the user asks
  otherwise. Report actual validation and material limitations.
- Keep changes scoped. Do not reformat unrelated code, leave TODO comments, or
  disable checks to make a change pass. Fix issues or file a concrete issue.
- Update the README roadmap and affected docs when scope, behavior, or operator
  requirements change. Create new documentation files only when asked.
- When addressing review feedback, fix valid findings, reply with the commit and
  explanation, resolve addressed threads, and recheck live review state. Keep
  the PR description and validation claims accurate as the change evolves.
