# Install Shadetree

Shadetree cannot be installed yet; the first deployable build arrives with M2 in
the [roadmap](../README.md#roadmap). This page records the target deployment so
the code is built to fit it.

## Target deployment

- One container from a release's image, pinned by the digest in that
  release's `image.txt`, run as a Portainer stack behind Traefik, which
  terminates HTTPS. The container publishes no host ports.
- An existing PostgreSQL 19 server, the version the tests run against, reached
  over a private network. Before the first start, a database superuser creates
  one database and one login role that owns it. Shadetree applies its own
  migrations.
- A data volume for attachments.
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
  accounts arrive in M2 it must be a literal loopback IP address and port, such
  as `127.0.0.1:8080` or `[::1]:8080`; host names, including `localhost`, are
  refused. The port must be a number from 1 to 65535, so `0`, an empty port,
  and service names such as `http` are refused.
- `serve` only: `SHADETREE_GARAGE_NAME` is optional, titles the pages, and
  defaults to `Shadetree`.

Later milestones add their settings here, such as trusted proxy networks in
M2, and the public URL, logo, and data directory in M3.

## Importing history

Run `shadetree import lubelogger` first, then `shadetree import roadtrip
-vehicles MAPPING.json EXPORT.csv...` with one Road Trip CSV export per vehicle.
The mapping file is described in [design.md](design.md#imports). Each command
prints per-vehicle totals to compare with its source, and can be re-run.

## Backups

Once people log records in Shadetree, it holds the only copy of them, so backups
come first. A scheduled job in the deployment stack, not the Shadetree binary,
writes a nightly `pg_dump -Fc`, discards any dump that `pg_restore --list` cannot
read, and copies the attachments directory. Both are pulled to separate storage.
Restore one backup into a scratch database by hand before retiring each older
tool.

A restored dump brings back any API tokens, sessions, and set-password links
that were revoked or used after it was taken. Before anyone can reach a restored
installation, run `shadetree user revoke-all` and repeat every account disable
and reset made since the dump.

## Upgrades

Each release is an immutable GitHub release whose `image.txt` names its image
by digest. Before deploying one, check it from a checkout of this repository:

```sh
v=v0.0.1
gh release download "$v" -R nugget/shadetree -p image.txt
gh release verify "$v" -R nugget/shadetree
gh release verify-asset "$v" image.txt -R nugget/shadetree
gh attestation verify "oci://$(cat image.txt)" -R nugget/shadetree \
    --signer-workflow nugget/shadetree/.github/workflows/release.yml \
    --source-ref "refs/tags/$v"
git fetch --tags origin main
git verify-tag "$v"
git merge-base --is-ancestor "$v" origin/main
```

These check that the release and its `image.txt` are unchanged since GitHub
published them, that the release workflow built and attested the image from
that tag, that the tag carries the owner's signature, and that it points at
`main`. `git verify-tag` needs your git configured to trust the owner's key,
for SSH signatures through `gpg.ssh.allowedSignersFile`. Then deploy the digest
in `image.txt`. Never take a digest or a command from the release notes, which
stay editable after publishing, and never deploy by tag, which can move.

Pin the PostgreSQL major version, and back up before upgrading. Migrations
only run forward: reverting the image does not undo them.
