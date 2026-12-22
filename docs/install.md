# Running Shadetree

The rewrite image defaults to `start`. It applies pending migrations and
serves the development API on loopback. Do not deploy this branch or point
it at an existing installation. Use `version` to inspect the build without
opening a database.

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

### Local fleet API

Use a fresh PostgreSQL 19 database and synthetic records. The image and
all database commands take one `SHADETREE_DATABASE_URL`. The login can
assume the database owner for migrations and for user and token commands.
It never needs to be a PostgreSQL superuser.

For a new, dedicated PostgreSQL container, mount
[`deploy/init-archive.sh`](../deploy/init-archive.sh) at
`/docker-entrypoint-initdb.d/10-shadetree.sh` read-only. Keep the image's
default `postgres` user and database. Supply separate private values for
`POSTGRES_PASSWORD` and the single-line `SHADETREE_DB_PASSWORD`. The script
uses the latter for the `shadetree` login. It runs only on an empty volume.
Changing a variable later does not rotate a password.

Alternatively, run this once in `psql` as the PostgreSQL administrator,
connected to the maintenance database. Choose unused names on a shared
server. The archive and login names can differ.

```sql
CREATE ROLE shadetree_owner NOLOGIN;
CREATE ROLE shadetree LOGIN;
\password shadetree
GRANT shadetree_owner TO shadetree WITH INHERIT FALSE, SET TRUE;
CREATE DATABASE shadetree OWNER shadetree_owner;
```

1. Run `just build`. Set `SHADETREE_DATABASE_URL` privately to a
   `postgres://` or `postgresql://` URL with the application username,
   host and database. Percent-encode reserved characters in credentials.
   Keep connection strings and tokens out of shell history and logs.
2. Run `dist/shadetree start`. It migrates the database, checks its
   history and grants, then listens on `127.0.0.1:8080`. Set
   `SHADETREE_LISTEN` to another loopback IP and port if needed. The
   development listener speaks plain HTTP. In a container, loopback
   is private to its network namespace.
3. In another private terminal with the same database URL, create the
   accounts you need. The first account has ordinary access unless you
   include `--admin`.

   ```sh
   dist/shadetree user add operator
   dist/shadetree user add editor --admin
   ```

   Choose a nonempty username without a leading dash, control characters
   or surrounding whitespace. The command returns `id` and `is_admin` as
   JSON. Reusing a name leaves the existing account unchanged and returns
   an error, even if the account is disabled.

   In a development container named `shadetree`, use
   `docker exec shadetree /shadetree user add operator` for the first example.

4. Run `dist/shadetree token issue operator workshop`. The JSON result
   includes the revocation `id` and the client `token`. This is the
   only time the secret is shown. Store both privately. An optional
   final RFC 3339 instant limits the token lifetime. If output fails,
   use the ID from the diagnostic to revoke the credential.
5. Request `GET http://127.0.0.1:8080/api/v1/vehicles` with one
   `Authorization: Bearer <token>` header. Keep the token out of URLs.
   The operator can read the [fleet summary](design.md#fleet-api). Issue
   a separate token to the editor for [full profiles](design.md#vehicle-profiles).
   Use `dist/shadetree token revoke ID` to withdraw a credential.

### Upgrading a rewrite database

Keep the same database and application login. Back up the archive and
stop the old server before starting the new image. The default `start`
command applies all pending files under a database lock, one transaction
per file. A failure rolls back that file and prevents startup. Earlier
files remain committed. Fix the cause and retry. A newer or incompatible
history stops startup too. Returning to an older schema requires restoring
a compatible backup. This process cannot upgrade a legacy installation.

### Separate migrations

The default login can deliberately assume ownership. To keep this power
out of the running server, run `dist/shadetree migrate` with the original
application login before each upgrade. Use the same login for `user` and
`token` commands. Both require a current schema. Migrations grant
privileges to the login that runs them.

Provision another login for `dist/shadetree serve` and give it the
application privileges without permission to switch roles. Run this once as the
PostgreSQL administrator in `psql`.

```sql
CREATE ROLE shadetree_api LOGIN;
\password shadetree_api
GRANT shadetree TO shadetree_api WITH INHERIT TRUE, SET FALSE;
```

Set `SHADETREE_DATABASE_URL` for each invocation. The server checks
the schema and permissions without running migrations. It still requires
a Shadetree administrator account for full profile routes.
