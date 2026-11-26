# Install Shadetree

The first deployable build comes with M2 in the
[roadmap](../README.md#roadmap). [deploy/compose.yaml](../deploy/compose.yaml)
is an example Portainer stack that runs Shadetree with its own PostgreSQL behind
the host's Traefik, reachable only on a tailnet. This page records the
deployment it targets.

## Target deployment

- One container from a pinned image tag, published to GitHub Container Registry
  for each version tag and run as a Portainer stack. The container publishes no
  host ports.
- The host's Traefik terminates HTTPS and routes to Shadetree over its Docker
  network. Until accounts arrive in M3, the route uses only an entrypoint bound
  to the host's tailnet address, and Shadetree's hostname resolves to that
  address; from M3 it may also use a public entrypoint.
- The image's GHCR package is private while the repository is, so Portainer
  pulls it with a GitHub token that has only `read:packages`, added as a
  ghcr.io registry.
- PostgreSQL runs in the same stack with its own volume, reachable only from
  Shadetree. Shadetree applies its own migrations.
- A data volume for attachments, from M4.
- Secrets come from the orchestrator, never from committed files. Missing or
  invalid required settings stop startup.
- The first admin account is created by running `shadetree user add` inside the
  container.

The repository ships only an example stack with placeholder hostnames and
secrets. Site-specific Portainer and Traefik settings and the backup job belong
in a private deployment repository.

## Configuration

Environment variables:

- `SHADETREE_DATABASE_URL` and `SHADETREE_TIMEZONE` (an IANA name) are required.
  A connection URL must percent-encode `/`, `?`, `#`, and `@` in its user name
  and password, and write any other `@` as `%40`. The scheme must be
  `postgres://` or `postgresql://`, in lowercase, at the very start. Shadetree
  refuses an ambiguous URL rather than risk logging part of its password, and a
  failure to connect, at startup or later, reports only its cause, such as a
  SQLSTATE code, never the user, database, or host. `Local` is refused as a timezone, so it never
  follows the host or container.
- `import lubelogger` also requires `SHADETREE_LUBELOGGER_DATABASE_URL`, a
  database restored from a LubeLogger `pg_dump`. Shadetree opens it read-only
  and refuses it if it is the Shadetree database, which it detects with
  `pg_control_system()`. PostgreSQL lets every role run that function unless
  a server administrator revokes it.
- `serve` only: `SHADETREE_LISTEN` defaults to `127.0.0.1:8080`. Until
  accounts arrive in M3 it must be a literal loopback IP address and port, such
  as `127.0.0.1:8080` or `[::1]:8080`, unless `SHADETREE_PUBLIC_URL` is set, as
  it is behind Traefik, where it is `:8080`. Without a public URL, host names,
  including `localhost`, are refused. The port must be a number from 1 to
  65535, so `0`, an empty port, and service names such as `http` are refused.
- `serve` only: `SHADETREE_PUBLIC_URL` is the URL people use, such as
  `https://shadetree.example.net`. Requests may use its host as well as
  localhost and loopback addresses; any other host gets a 421 response.
- `serve` only: `SHADETREE_GARAGE_NAME` is optional, titles the pages, and
  defaults to `Shadetree`.

Later milestones add their settings here, such as trusted proxy networks in
M3, and the logo and data directory in M4.

## Importing history

Run `shadetree import lubelogger` first, then `shadetree import roadtrip
-vehicles MAPPING.json EXPORT.csv...` with one Road Trip CSV export per vehicle,
or a directory of them. The mapping file is described in
[design.md](design.md#imports). Each command prints per-vehicle totals to
compare with its source, and can be re-run.

In the example stack, put the files in `IMPORT_DIR`, which is mounted read-only
at `/imports`, and run the commands in the app container. It has no shell, so
name the export directory rather than a wildcard:

```sh
docker exec shadetree-app-1 /shadetree import roadtrip -vehicles /imports/vehicles.json /imports/roadtrip
```

For LubeLogger, restore its `pg_dump` into a separate database on the stack's
PostgreSQL and pass that database's URL:

```sh
docker exec shadetree-postgres-1 createdb -U shadetree lubelogger_import
docker exec -i shadetree-postgres-1 psql -U shadetree -d lubelogger_import < lubelogger.sql
docker exec -e SHADETREE_LUBELOGGER_DATABASE_URL='postgres://shadetree:PASSWORD@postgres:5432/lubelogger_import?sslmode=disable' \
  shadetree-app-1 /shadetree import lubelogger
```

## Backups

Once people log records in Shadetree, it holds the only copy of them, so backups
come first. A scheduled job in the deployment stack, not the Shadetree binary,
writes a nightly `pg_dump -Fc`, discards any dump that `pg_restore --list` cannot
read, and copies the attachments directory. Both are pulled to separate storage.
Restore one backup into a scratch database by hand before retiring each older
tool.

A restored dump brings back any sessions and set-password links that were
revoked or used after it was taken. Before anyone can reach a restored
installation, run `shadetree user revoke-all` and repeat every account disable
and reset made since the dump.

## Upgrades

Pin the PostgreSQL major version and the image tag, and back up before
upgrading. Migrations only run forward: reverting the image does not undo them.
