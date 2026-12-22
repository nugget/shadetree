# Running Shadetree

The rewrite has no deployable service. Its image prints the build identity
and exits. Do not point an existing installation at this branch.

## Existing installations

Use the instructions and stack from the version you run, such as the
[v0.0.8 installation guide](https://github.com/nugget/shadetree/blob/v0.0.8/docs/install.md).
Keep the legacy database and its file volume together. A database dump
alone cannot recover the old application's attachments.

The [Compose example](../deploy/compose.yaml) and `just backup-check FILE`
still describe the legacy service. A Git stack can track a branch for its
Compose file and a separate tag for its image. Check both references before
changing either. The maintainer's release workflow can move `:release`.
To identify a published image, `just verify-release vX.Y.Z` checks the tag
against your trusted signing keys, the immutable release and the image
attestation, then prints the digest reference.

The rewrite needs a fresh database. Keep any transfer of historical data
separate from schema installation. Verify a restore of both sources before
retiring either copy.

## Development

Run `just version` from a checkout. It needs no application settings.
`just test` and `just ci` start PostgreSQL 19 in Docker on
`127.0.0.1:55432`. Each integration test gets a disposable database.
`just db-down` removes the development container and keeps the volume.
`just db-destroy` also deletes that volume.

To use another dedicated test server, set `SHADETREE_TEST_DATABASE_URL`
to a lowercase `postgres://` or `postgresql://` URL. The test role needs
permission to create databases and roles. Never use production credentials
or a production server for these tests.
