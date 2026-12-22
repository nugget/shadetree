# Shadetree design

The [roadmap](../README.md#roadmap) distinguishes the working design from
the features the command supports today. The first goal is a trustworthy
archive that a person can maintain through the API.

## Fixed decisions

- One installation holds a fleet and local user accounts. A technician
  participates through a user account. A workshop can be an outside shop.
- PostgreSQL 19 holds the records and original media. The rewrite starts
  from an empty database. Earlier releases remain available in Git history.
- Use one Go binary, pgx and the standard library. Keep the command boundary
  small. Pass cancellation, deadlines and authenticated identity into storage.
- Use the same domain types for Go and JSON. Check the field names, SQL
  types, precision and nullability against PostgreSQL. A single API action
  may write several related rows.
- Keep the original units, currency, local date and available precision.
  Display preferences never change the evidence. When an instant is known,
  keep the source time zone or offset too. Leave an unknown time absent.
- Retain original documents independently of interpretation. Associate
  evidence with the records it supports. Corrections update the record.
  Withdrawals preserve the row and its relationships.
- Require authenticated API writes. Resolve the user, set the transaction's
  actor and let PostgreSQL stamp attribution. Reserve the owner role for
  migrations and administration. The service must authenticate the actor
  before asserting it to the database.
- Use synthetic fixtures only. The database used to explore the design and
  its vehicle rows are private. Only reviewed definitions and public
  installation defaults belong in the initial migration.

## Development and CI

`just ci` runs locally and in GitHub Actions. The gate checks formatting,
module consistency, lint, vet, race tests, coverage generation, known
vulnerabilities, pure Go builds for Linux amd64 and arm64, the amd64 image
build and the legacy Compose configuration. The Go version in `go.mod`
must match the pinned Docker builder. Lint and vulnerability tooling live in
separate modules under `tools/`.

Use focused branches and signed commits. Review rewrite work against
`rewrite` or its preceding draft until the API and recovery path are ready
for review against `main`. Keep the legacy application out of the build.
Consult its tests and parsers in Git history when checking assumptions.

## Release boundary

Only the maintainer releases from a clean, tested `main`. A signed version
tag starts the workflow that builds and attests the image, publishes the
immutable release and promotes the newest one to `:release`. A branch
push runs no release. Keep the tag ruleset, required Go CI check, signing
keys and release immutability in place. A trusted signing key is checked
separately by `just verify-release`. See [operator guidance](install.md)
before changing a production stack.
