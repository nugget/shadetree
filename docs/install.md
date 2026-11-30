# Install Shadetree

Shadetree deploys as a Portainer stack from this repository. A deployment
serves its token-protected API publicly through Traefik; the pages, which have
no sign-in until the web UI arrives in the [roadmap](../README.md#roadmap),
never leave the container. This page records the deployment as it is and as
it will grow.

## Target deployment

[`deploy/compose.yaml`](../deploy/compose.yaml) is the production stack, and
Portainer deploys it from this repository's `main` branch as a git stack:

- Shadetree, from the `ghcr.io/nugget/shadetree:release` image, which the
  release workflow moves to each new release once it is published, and its
  own PostgreSQL 19, the version the tests run against. Shadetree applies its
  own migrations at startup.
- Shadetree and PostgreSQL share an internal network, `<stack>_backend`.
  Shadetree reaches PostgreSQL as `postgres.<stack>_backend`, a name only
  that network answers. Its DNS resolver never looks names up over the
  container's networks, so a container elsewhere that answers to `postgres`
  cannot take the connection, even while PostgreSQL restarts. It also
  requires SCRAM authentication, so the password is never sent in the clear.
- Shadetree also joins `SHADETREE_EDGE_NETWORK`, the Docker network on which
  Traefik reaches the containers it routes to, so Traefik can reach its API.
  Traefik forwards each API request over that network as plain HTTP, token
  included. Docker's default capabilities let a container redirect its
  neighbors' traffic, so any other container on that network that is
  compromised could intercept tokens. Dropping the `NET_RAW` capability from
  every container on it, or giving Traefik and Shadetree a network of their
  own, prevents that.
- Shadetree runs as a non-root user with a read-only root filesystem, no
  capabilities, and a tmpfs at `/tmp`, and publishes no ports. Its health
  check, `shadetree health`, passes only while the database answers.
- Each container keeps at most three 10 MB log files, so `docker logs` and
  Portainer show recent history only.
- Traefik routes only the API to Shadetree: requests for `/api/` on
  `TRAEFIK_HOSTNAME`, over HTTPS, reach a listener inside the container that
  answers the API alone, and every API request needs a token. The pages, which
  have no sign-in, and the health check stay on loopback inside the container,
  where neither Traefik nor any other container can reach them.
- PostgreSQL's port is published where `POSTGRES_PUBLISH` says, for `psql` or
  pgAdmin, such as on the host's tailnet address; without it, only on the
  host's loopback at a random port. Every login needs the password. Its
  `shadetree` role is a superuser, as the official image creates it, and
  Shadetree uses the same role, so treat the password as full control of the
  database.
- PostgreSQL keeps its data in a named volume whose name carries the major
  version. Attachments get a data volume when they arrive.
- The first admin account is created inside the container, as in
  [Accounts and tokens](#accounts-and-tokens).

Every site-specific value is a stack environment variable set in Portainer,
never a committed file, and missing required values stop the stack before it
starts:

- `SHADETREE_IMAGE` (required): `ghcr.io/nugget/shadetree:release` to run
  each new release as it is published, or one release's digest from its
  `image.txt`, as `just verify-release` prints it, to pin that release.
- `POSTGRES_PASSWORD` (required): a long random secret that is URL-safe,
  because it is part of Shadetree's database URL, such as the output of
  `openssl rand -hex 32`. PostgreSQL reads it only when its volume is first
  created; after that, changing the variable alone locks Shadetree out. To
  change it, first set the new password in PostgreSQL with `docker exec -it
  <stack>-postgres-1 psql -U shadetree -d shadetree -c '\password
  shadetree'`, then update the variable and redeploy. If a first deploy
  failed and you change the password before retrying, remove the
  `<stack>_postgres19` volume first; deleting the stack in Portainer keeps it.
- `SHADETREE_TIMEZONE` (required): the garage's IANA timezone.
- `SHADETREE_GARAGE_NAME` (optional): titles the pages.
- `POSTGRES_PUBLISH` (optional): where to publish PostgreSQL, as
  `ADDRESS:PORT`, such as the host's tailnet address and `5432`.
- `TRAEFIK_HOSTNAME` (required): the API's public host name.
- `TRAEFIK_CERTRESOLVER` (required): the Traefik certificate resolver for that
  name.
- `SHADETREE_EDGE_NETWORK` (required): the existing Docker network on which
  Traefik reaches the containers it routes to.
- `TRAEFIK_ENTRYPOINT` (optional): the Traefik entrypoint, `websecure` when
  unset.

To set it up in Portainer, add a stack from a Git repository: this
repository's URL, the reference `refs/heads/main`, and the compose path
`deploy/compose.yaml`, with the variables above. Turn on automatic updates
by polling, with both force redeployment and image re-pull. Portainer
otherwise redeploys only when `main` changes, so a new release would wait for
the next commit. With force redeployment, every poll pulls the image and
redeploys, but Compose recreates Shadetree only when `:release` names a new
image or the stack file changed, so a poll with nothing new restarts nothing.

Each Shadetree stack on a host gets its own backend network, volume, and
Traefik router, all named for the stack.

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
- `serve` and `health`: `SHADETREE_LISTEN` defaults to `127.0.0.1:8080`;
  `health` reads it to find the server it checks. It serves the pages, which
  have no sign-in, so it must be a literal loopback IP address and port, such
  as `127.0.0.1:8080` or `[::1]:8080`; host names, including `localhost`, are
  refused. The port must be a number from 1 to 65535, so `0`, an empty port,
  and service names such as `http` are refused.
- `serve`: `SHADETREE_API_LISTEN` is optional. When set, `serve` also
  listens there and answers only the API, which needs a token on every
  request, so a reverse proxy can expose it without the pages. Its host must
  be a literal IP address, or empty for every interface, such as `:8081`, and
  its port must differ from `SHADETREE_LISTEN`'s. `health` refuses the same
  invalid values, though it does not use the address.
- `serve` only: `SHADETREE_GARAGE_NAME` is optional, titles the pages, and
  defaults to `Shadetree`.

Later milestones add their settings here, such as trusted proxy networks in
M2, and the public URL, logo, and data directory in M3.

## Accounts and tokens

API clients authenticate with tokens, which the `user` and `token` commands
manage. They need only `SHADETREE_DATABASE_URL`, never migrate the database,
and refuse one whose schema does not match their build. Run them inside the
container, where the build always matches. The image has no shell and its
binary is `/shadetree`, so use the full path: in Portainer's console, as a
custom command such as `/shadetree token list`, or with `docker exec`:

```sh
docker exec <stack>-shadetree-1 /shadetree user add -admin -name "Your Name" you
docker exec <stack>-shadetree-1 /shadetree token create -name laptop -expires 90d you  # prints the token once
docker exec <stack>-shadetree-1 /shadetree token list
docker exec <stack>-shadetree-1 /shadetree token revoke TOKEN_ID     # or the whole token, if it leaked
docker exec <stack>-shadetree-1 /shadetree user disable someone      # also revokes their tokens
```

They also run as `shadetree` from a build of the matching release, against
the database's published port.

Clients send the token in an `Authorization: Bearer` header. `GET
/api/v1/whoami` answers with the user and token it names, which is a quick way
to check one, and `GET /api/v1/version` with the running build.

## Importing history

Run `shadetree import lubelogger` first, then `shadetree import roadtrip
-vehicles MAPPING.json EXPORT.csv...` with one Road Trip CSV export per vehicle.
The mapping file is described in [design.md](design.md#imports). Each command
prints per-vehicle totals to compare with its source, and can be re-run.
Inside the deployed container, they can name only a database whose
container shares one of Shadetree's networks, including Traefik's, because
Docker answers those names itself and the container sends no lookups to
outside DNS. Reach any other database by its IP address.

## Backups

Once people log records in Shadetree, it holds the only copy of them, so backups
come first. The stack has no backup job yet. M2 adds one as a service in
`deploy/compose.yaml`, not the Shadetree binary, that writes a nightly `pg_dump
-Fc`, discards any dump that `pg_restore --list` cannot read, and copies the
attachments directory, for pulling to separate storage. Until then, back up by
hand, at least before each upgrade:

```sh
docker exec <stack>-postgres-1 pg_dump -Fc -U shadetree shadetree > shadetree.dump
```

Restore one backup into a scratch database by hand before retiring each older
tool.

A restored dump brings back any API tokens, sessions, and set-password links
that were revoked or used after it was taken. Before anyone can reach a restored
installation, run `shadetree user revoke-all` and repeat every account disable
and reset made since the dump.

## Upgrades

A release deploys itself. Each release is an immutable GitHub release whose
`image.txt` names its image by digest. Once it is published, the release
workflow moves the `ghcr.io/nugget/shadetree:release` tag to that digest, for
the newest release only, so re-running an older release never rolls
production back. A stack that runs `:release`, set up as above with force
redeployment, picks it up at Portainer's next poll, or at once with Pull and
redeploy.

That trusts the release workflow and the registry. Production runs whatever
`:release` names, and only the release workflow is meant to move it, after
its own checks: a tag that the owner pushed and that GitHub verifies as
signed, on `main`, that passed CI, with an attested image. The workflow does
not check whose key signed the tag; `just verify-release` checks that against
the keys your git trusts. Anyone else who can push to the package could move
`:release` too. The stack file comes from `main`, so a change to it reaches
production at the next update, before any release.

To pin one release instead, check it with `just verify-release vX.Y.Z` from a
checkout of this repository, then set `SHADETREE_IMAGE` to the digest it
prints. The script runs these checks:

```sh
v=v0.0.1
gh release download "$v" -R nugget/shadetree -p image.txt
gh release verify "$v" -R nugget/shadetree
gh release verify-asset "$v" image.txt -R nugget/shadetree
git fetch --no-tags https://github.com/nugget/shadetree.git \
    "+refs/tags/$v:refs/verify/$v" "+refs/heads/main:refs/verify/main"
git verify-tag "refs/verify/$v"
git merge-base --is-ancestor "refs/verify/$v" refs/verify/main
gh attestation verify "oci://$(cat image.txt)" -R nugget/shadetree \
    --signer-workflow nugget/shadetree/.github/workflows/release.yml \
    --source-ref "refs/tags/$v" \
    --source-digest "$(git rev-parse "refs/verify/$v^{commit}")"
git update-ref -d "refs/verify/$v" && git update-ref -d refs/verify/main
```

These check that the release and its `image.txt` are unchanged since GitHub
published them, that the tag carries the owner's signature and points at
`main`, and that the release workflow built and attested the image from
exactly the commit that tag names. The tag and `main` are fetched from the
canonical repository rather than `origin`, which in a fork or mirror could
serve a different tag of the same name. `git verify-tag` needs your git
configured to trust the owner's key, for SSH signatures through
`gpg.ssh.allowedSignersFile`. Never take a digest or a command from the
release notes, which stay editable after publishing.

After the redeploy, check what is running. The container log's "starting"
event names the build, and `GET /api/v1/version`, with a token, reports the
same identity as `shadetree version` along with when the server started:
its version, commit, branch, build time and `user@host`, Go version, and
platform.

Pin the PostgreSQL major version, and back up before upgrading. Migrations
only run forward: reverting the image does not undo them.
