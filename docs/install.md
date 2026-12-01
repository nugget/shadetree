# Install Shadetree

Shadetree deploys as a Portainer stack, from this repository or from your own
copy of its example stack. A deployment serves its token-protected API
publicly through Traefik and backs up its database and stored files each
night; the pages, which have no sign-in until the web UI arrives in the
[roadmap](../README.md#roadmap), never leave the container. This page records
the deployment as it is and as it will grow.

## Target deployment

[`deploy/compose.yaml`](../deploy/compose.yaml) is an example production
stack. Deploy it as a Portainer git stack from this repository's `main`
branch, and each change to it here reaches your production at its next
update. Or copy it into a repository of your own and deploy that, and a
change here reaches your production only when you copy it. It runs:

- Shadetree, from the `ghcr.io/nugget/shadetree:release` image, which the
  release workflow moves to each new release once it is published, and its
  own PostgreSQL 19, the version the tests run against. Shadetree applies its
  own migrations at startup.
- A backup service, on PostgreSQL's image, that each night keeps a backup of
  the database only after restoring it, and copies the stored files beside
  it, in a host directory for another machine to pull.
  [Backups](#backups) describes it.
- Shadetree, PostgreSQL, and the backup service share an internal network,
  `<stack>_backend`.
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
  check, `shadetree health`, passes only while the database answers. The
  backup service runs the same way, as `SHADETREE_BACKUP_USER`.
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
  version. Shadetree keeps its file store in another, `<stack>_data`,
  mounted at `/data`, which `SHADETREE_DATA_DIR` names. When Docker first
  creates Shadetree's container with the empty volume, it gives the volume
  the owner and mode of the image's `/data`: `65532:65532`, the image's
  non-root user, and 0750. The backup service mounts the volume read-only
  and joins its group, `65532`, which can read every stored file and change
  none.
- The first admin account is created inside the container, as in
  [Accounts and tokens](#accounts-and-tokens).

In the example, every site-specific value is a stack environment variable set
in Portainer, never a committed file, and missing required values stop the
stack before it starts:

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
- `SHADETREE_BACKUP_DIR` (required): the host directory, as an absolute path,
  that receives the backups, with the stored files' copies in its
  `files/sha256/`. It must exist before the stack deploys, as
  [Backups](#preparing-the-backup-directory) shows. A stack set up before the
  backup service arrived fails to update until this is set.
- `SHADETREE_BACKUP_USER` (optional): the `UID:GID` that the backup service
  runs as and writes its files as, `1000:1000` when unset. It must be able to
  write `SHADETREE_BACKUP_DIR`.
- `SHADETREE_BACKUP_HOUR` (optional): the hour of the nightly backup, from 0
  to 23 in `SHADETREE_TIMEZONE`, `2` when unset.
- `SHADETREE_BACKUP_KEEP` (optional): how many verified backups to keep, `14`
  when unset.

To set it up in Portainer, prepare the backup directory, then add a stack
from a Git repository: this repository's URL, the reference `refs/heads/main`,
and the compose path `deploy/compose.yaml`, or your own copy's, with the
variables above. Turn on automatic updates
by polling, with both force redeployment and image re-pull. Portainer
otherwise redeploys only when `main` changes, so a new release would wait for
the next commit. With force redeployment, every poll pulls the image and
redeploys, but Compose recreates Shadetree only when `:release` names a new
image or the stack file changed, so a poll with nothing new restarts nothing.

Each Shadetree stack on a host gets its own backend network, volume, and
Traefik router, all named for the stack, and needs a backup directory of its
own.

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
- `serve`: `SHADETREE_DATA_DIR` is optional and names the directory of
  Shadetree's file store, where each file is named by its SHA-256. Nothing
  writes files yet, and while it is unset `serve` opens no store. When set,
  it must be an absolute path, such as `/data`, with no trailing slash,
  repeated slash, or `.` or `..` element, and not `/`. At start, before it
  touches the database, `serve` creates `sha256/` and `tmp/` there, with
  mode 0750, if they are missing, proves it can store a file by storing a
  probe file the way it stores every file and removing it, removes temporary
  files that interrupted writes left more than a day before, and logs
  `file store checked`. If any of that
  fails, it stops before it migrates, with an error that names the variable,
  such as `SHADETREE_DATA_DIR: mkdirat sha256: permission denied` for a
  directory owned by root. `health` refuses the same invalid values, though
  it does not use the directory. The image's `/data` is an empty directory
  owned by its non-root user, `65532:65532`, with mode 0750, so an empty
  named volume mounted there takes that owner and mode.

Later milestones add their settings here, such as trusted proxy networks in
M2; the public URL, and intake's model server and paperless-ngx connection in
M3; and the logo in M4.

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
prints per-vehicle totals to compare with its source, and can be re-run. The
importers create the vehicles they name and can't yet attach fuel to a vehicle
entered through the API, so don't run them against a database whose vehicles
were entered that way: each vehicle would appear twice.
Inside the deployed container, they can name only a database whose
container shares one of Shadetree's networks, including Traefik's, because
Docker answers those names itself and the container sends no lookups to
outside DNS. Reach any other database by its IP address.

## Backups

Once people log records in Shadetree, it holds the only copy of them, so the
stack backs itself up. Each night at `SHADETREE_BACKUP_HOUR`, and at start
when no backup was kept since that hour last came around, the backup service
keeps a backup of the database only after proving that it restores, then
backs up the file store beside it:

1. It dumps the database with `pg_dump -Fc` to a `.part` file in
   `SHADETREE_BACKUP_DIR`, then counts each table's rows again. If a count
   changed during the dump, it discards the dump and tries again.
2. It restores the dump into a scratch database, `shadetree_verify`, on the
   same server, compares each table's row count there with the live
   database's, and lists the stored files that the dump names.
3. If every count matches, it renames the file
   `shadetree-YYYYMMDDTHHMMSSZ.dump`, in UTC, then deletes all but the newest
   `SHADETREE_BACKUP_KEEP` backups. Otherwise it deletes the `.part` file.
4. It copies each stored file that `files/sha256/` in
   `SHADETREE_BACKUP_DIR` lacks, under the file's own name, and keeps a copy
   only once it hashes to that name, so a file damaged in the store never
   reaches the backups. Copies are never deleted, so they outlive the dumps
   that name them, as the stored files do.
5. It checks that every file the new dump names is in `files/sha256/` and
   still hashes to its name. That rereads every copy the dump names each
   night, so one that decays shows up before a restore needs it. Copies that
   no row names are kept but not reread.

When a dump fails, the service tries again every 5 minutes and leaves the
earlier backups as they are. An attempt also fails, instead of waiting, if a
table stays locked for more than a minute, such as by a schema change left
uncommitted, or if its dump or its restore takes more than an hour. A file
missing or damaged fails only the files' part: the service keeps the dump,
since the database is worth keeping whatever became of a file, and checks
the files again the next night.

`docker logs <stack>-backup-1` shows each attempt. A good night logs
`verified NAME: N rows in T tables, SIZE`, then
`files for NAME: F named, all present and whole; C copied`. A gap logs
`FAILED: files for NAME: M of F named files missing or damaged, B would not copy`
instead. M counts named files that are missing from `files/sha256/` or don't
hash to their names there. B counts files that failed to copy, such as one
that doesn't hash to its name in the store itself, which then has no good
copy in the backups. The container is unhealthy while its last attempt
failed, its last check of the files found a gap, or its newest backup is
more than 26 hours old. The files check's result lives in the container's
memory, so a restart forgets a gap until the next night's check finds it
again. Docker does nothing about an unhealthy container, so watch for it, or
have a stale backup fail the pull, as below.

[`just backup-check`](#checking-a-backup) names each file missing or damaged
in the copies beside a dump. Delete a damaged copy, and the next backup
copies it again from the store, if the store's own copy is whole.

The service refuses a database that holds no rows at all, so a database that
was lost and recreated empty never pushes out the good backups. A new
deployment has none until its first account exists, so until then the service
logs `FAILED` every 5 minutes and turns unhealthy after 15 minutes. Create the
first admin, as in [Accounts and tokens](#accounts-and-tokens), and the next
attempt keeps a backup. The guard ends with the first row, though: after a
loss, restore before you add an account, or the backups of the near-empty
database push out the good ones after `SHADETREE_BACKUP_KEEP` nights.

The backups sit on the same host as the database, so pull them to other
storage, and keep the pulled copies. The file copies take as much space as
the file store, on the host and wherever they are pulled.

### Preparing the backup directory

The service writes each file with mode 0640, readable by `SHADETREE_BACKUP_USER`
and by the file's group. That group is the service's own unless the directory
has the setgid bit. So to let another machine pull the backups, create a pull
account, then the directory with that account's group and the setgid bit.
The service creates `files/sha256/` inside it with mode 0750, and new
directories inherit the setgid bit, so the file copies get that group too.
Make the pull account a system account, so it cannot take UID 1000, the
default `SHADETREE_BACKUP_USER`. For an account named `backup-pull`:

```sh
sudo useradd --system --create-home --shell /bin/sh backup-pull
sudo install -d -o 1000 -g backup-pull -m 2750 /srv/shadetree/backups
```

Restrict the pull account's SSH key to reading that directory with `rrsync`,
which ships with rsync. On Debian it is a Python script, and the rsync package
does not install Python, so install both with `sudo apt install rsync
python3`. Then, in the pull account's `authorized_keys`:

```text
command="/usr/bin/rrsync -ro /srv/shadetree/backups",restrict ssh-ed25519 AAAA...
```

Pull without `--delete`, so the pulled copies outlive the host's own
retention. The pull is recursive, so it brings `files/` along. `--exclude`
skips a dump or a file copy still being checked, should a pull ever overlap
a backup; a pull without it may bring a `.part` file along, which nothing
names and `just backup-check` ignores:

```sh
rsync -rt --exclude='*.part' backup-pull@HOST:/ shadetree-backups/
```

To have a stale backup fail the pull, so the pulling machine's own alerts
report it, point the key's `command` at a script that checks first. Install
it owned by root, mode 0755, where the pull account cannot write. Its `case`
answers the remote-path check that some pulling machines run before they
save a pull, such as TrueNAS 25.10's `test -d /`, which `rrsync` alone
refuses:

```sh
#!/bin/sh
case "${SSH_ORIGINAL_COMMAND:-}" in
    'test -d /' | 'ls -d /') exit 0 ;;
esac
if [ -z "$(find /srv/shadetree/backups -maxdepth 1 -name 'shadetree-[0-9]*Z.dump' -mmin -1500)" ]; then
    echo "no verified Shadetree backup in the last 25 hours" >&2
    exit 1
fi
exec /usr/bin/rrsync -ro /srv/shadetree/backups
```

### Restoring a backup

Restore beside the live database, then swap the two, so a failed restore
leaves the live database as it was. A restored backup also brings back every
API token that was revoked after it was taken, so revoke them all before
Shadetree serves again. With `FILE` the backup to restore:

1. In Portainer, turn off the stack's automatic updates, or its next poll
   starts the stopped containers again. Note the accounts disabled and added
   since the backup was taken, which the restored database lacks, from
   `docker exec <stack>-shadetree-1 /shadetree user list`. If Shadetree does
   not run, ask PostgreSQL instead:
   `docker exec <stack>-postgres-1 psql -U shadetree -d shadetree -c 'SELECT username, disabled_at, created_at FROM users ORDER BY created_at'`.
2. Stop Shadetree and the backup service:

   ```sh
   docker stop <stack>-shadetree-1 <stack>-backup-1
   ```

3. Restore the backup into a new database, then revoke every token in it,
   writing a `token_revoked` event for each, as `user revoke-all` does. The
   restore's own errors can quote rows, so its session keeps them out of
   PostgreSQL's log:

   ```sh
   docker exec <stack>-postgres-1 psql -U shadetree -d postgres -v ON_ERROR_STOP=1 -c 'DROP DATABASE IF EXISTS shadetree_restore' -c 'CREATE DATABASE shadetree_restore'
   sudo cat FILE | docker exec -i -e PGOPTIONS='-c log_min_messages=panic -c log_min_error_statement=panic' <stack>-postgres-1 pg_restore -U shadetree -d shadetree_restore --exit-on-error --single-transaction
   docker exec <stack>-postgres-1 psql -U shadetree -d shadetree_restore -v ON_ERROR_STOP=1 -c "WITH r AS (UPDATE auth_tokens SET revoked_at = now() WHERE revoked_at IS NULL RETURNING id, public_id) INSERT INTO events (entity_type, entity_id, action, note, data) SELECT 'auth_tokens', id, 'token_revoked', 'restore', jsonb_build_object('public_id', public_id, 'note', 'revoke-all') FROM r"
   ```

   If any of these fails, stop here: the live database is untouched. Start
   the containers again and turn automatic updates back on.
4. Swap the restored database in, and keep the one it replaces under a name
   with the time in UTC. This first closes every other session on both
   databases, such as a psql or pgAdmin one, then renames both in one
   transaction:

   ```sh
   docker exec <stack>-postgres-1 psql -U shadetree -d postgres -v ON_ERROR_STOP=1 -c "SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE datname IN ('shadetree', 'shadetree_restore')" -c "ALTER DATABASE shadetree RENAME TO shadetree_replaced_$(date -u +%Y%m%d%H%M%S); ALTER DATABASE shadetree_restore RENAME TO shadetree"
   ```

   If it prints an `ERROR`, nothing was renamed: start the containers again
   and turn automatic updates back on.
5. Start the containers:

   ```sh
   docker start <stack>-shadetree-1 <stack>-backup-1
   ```

   If the restore undoes a release, such as one with a bad migration, instead
   set `SHADETREE_IMAGE` to the digest of the release that was running when
   the backup was taken, which redeploys and starts the stack. Keep it pinned
   until a fixed release ships: the newer image would apply its migrations
   again.
6. Disable each account from step 1 again, with `docker exec
   <stack>-shadetree-1 /shadetree user disable NAME`, and add again each one
   created since the backup, with `user add`. Then issue new tokens with
   `token create`, and turn automatic updates back on. The replaced database
   stays until you drop it: list the databases with `docker exec
   <stack>-postgres-1 psql -U shadetree -d postgres -l`, and once the
   restored one has proved itself, drop the old one by its name:

   ```sh
   docker exec <stack>-postgres-1 psql -U shadetree -d postgres -c 'DROP DATABASE shadetree_replaced_YYYYMMDDHHMMSS'
   ```

### Restoring stored files

Restoring the database leaves the file store as it is. A file stored after
the backup was taken stays in the store, named by no row, which does no
harm.

If the data volume is lost or damaged, copy the files back from the
backups. With `BACKUP_DIR` the backup directory, `SHADETREE_BACKUP_DIR` or a
copy pulled back from other storage:

1. In Portainer, turn off the stack's automatic updates, or its next poll
   starts Shadetree again. If the volume itself is gone, redeploy the stack
   first, so Compose creates it again. Then stop Shadetree:

   ```sh
   docker stop <stack>-shadetree-1
   ```

2. Copy back each file that the volume lacks, or holds damaged, from a root
   container on the stack's own PostgreSQL image, with no network:

   ```sh
   image=$(docker inspect --format '{{.Config.Image}}' <stack>-postgres-1)
   docker run --rm --network none --entrypoint /bin/sh \
     --mount type=volume,source=<stack>_data,target=/data,volume-nocopy \
     --mount type=bind,source=BACKUP_DIR/files,target=/restore,readonly \
     "$image" -euc '
       t=/data/tmp/restore.part
       trap "rm -f $t" EXIT
       trap "exit 130" INT
       trap "exit 143" TERM
       mkdir -p /data/sha256 /data/tmp
       chown 65532:65532 /data /data/sha256 /data/tmp
       chmod 0750 /data /data/sha256 /data/tmp
       n=0 bad=0
       for f in /restore/sha256/*; do
         d=${f##*/}
         case "$d" in *[!0-9a-f]*) continue ;; esac
         [ "${#d}" -eq 64 ] || continue
         s=/data/sha256/$d
         if [ -f "$s" ] && [ "$(sha256sum < "$s" | cut -d" " -f1)" = "$d" ]; then
           continue
         fi
         cp "$f" "$t"
         if [ "$(sha256sum < "$t" | cut -d" " -f1)" != "$d" ]; then
           rm -f "$t"
           echo "$d: the backup copy does not match its name" >&2
           bad=$((bad + 1))
           continue
         fi
         chown 65532:65532 "$t"
         chmod 0640 "$t"
         mv "$t" "$s"
         n=$((n + 1))
       done
       sync
       echo "restored $n files; $bad backup copies damaged"
       [ "$bad" -eq 0 ]'
   ```

   It moves a copy into place only once the copy hashes to its name. It
   names a copy that doesn't, leaves it out, restores the rest, then ends
   with an error. Take each file it names from another copy of the backups,
   such as the pulled one, into `BACKUP_DIR/files/sha256/` and run it again,
   or accept that the file is lost. It syncs what it restored before it
   ends, and removes its temporary file even on an error or Ctrl-C; a later
   run removes one that `docker kill` left, which `serve` never would, since
   the name isn't one the store makes. It also gives the volume, `sha256/`,
   and `tmp/` the store's owner and mode, so it repairs a volume that a
   container created as root, too.
3. Check that the store holds every file the database names. This lists
   the names into `named.txt` in the current directory, then hashes each
   file, read-only. The list ends with a line `end` only when every query
   behind it succeeded, and the check refuses a list without it, so a
   listing that failed, such as with PostgreSQL down, can't pass as empty:

   ```sh
   docker exec -i <stack>-postgres-1 psql -AtqX -v ON_ERROR_STOP=1 -U shadetree -d shadetree > named.txt <<'SQL'
   SELECT format('SELECT encode(%I, ''hex'') FROM %I.%I WHERE %I IS NOT NULL',
                 a.attname, n.nspname, c.relname, a.attname)
   FROM pg_attribute a
   JOIN pg_class c ON c.oid = a.attrelid
   JOIN pg_namespace n ON n.oid = c.relnamespace
   WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p') AND a.attnum > 0
     AND NOT a.attisdropped AND a.atttypid = 'bytea'::regtype
     AND a.attname LIKE '%\_sha256' \gexec
   SELECT 'end';
   SQL
   docker run --rm --network none --entrypoint /bin/sh \
     --mount type=volume,source=<stack>_data,target=/data,readonly,volume-nocopy \
     --mount type=bind,source="$PWD/named.txt",target=/named.txt,readonly \
     "$image" -euc '
       if [ "$(tail -n 1 /named.txt)" != end ]; then
         echo "named.txt is incomplete: list the files again" >&2
         exit 1
       fi
       n=0 gap=0
       while read -r d; do
         [ "$d" = end ] && break
         n=$((n + 1))
         f=/data/sha256/$d
         if [ ! -f "$f" ] || [ "$(sha256sum < "$f" | cut -d" " -f1)" != "$d" ]; then
           echo "missing or damaged: $d" >&2
           gap=$((gap + 1))
         fi
       done < /named.txt
       echo "$n files named, $gap missing or damaged"
       [ "$gap" -eq 0 ]'
   ```

   It lists the same files that the nightly check does, so a file it
   reports is one the database still names. Delete `named.txt` afterwards.
4. Start Shadetree, and turn automatic updates back on:

   ```sh
   docker start <stack>-shadetree-1
   ```

   It logs `file store checked`.

A volume owned by root stops `serve` at start with an error that names the
variable, such as
`SHADETREE_DATA_DIR: mkdirat sha256: permission denied`. To fix one without
a restore, run the same container with only the three lines that set up the
store's directories:

```sh
image=$(docker inspect --format '{{.Config.Image}}' <stack>-postgres-1)
docker run --rm --network none --entrypoint /bin/sh \
  --mount type=volume,source=<stack>_data,target=/data,volume-nocopy \
  "$image" -euc '
    mkdir -p /data/sha256 /data/tmp
    chown 65532:65532 /data /data/sha256 /data/tmp
    chmod 0750 /data /data/sha256 /data/tmp'
```

### Checking a backup

To check a backup without touching production, such as one pulled to other
storage, run this from a checkout of this repository:

```sh
just backup-check FILE
```

It restores the file the way the restore above does, into a throwaway
PostgreSQL 19 container with no network and its data in memory. Then it
prints each table's row count and a line, `FILE: N rows in T tables`,
whose counts match the backup service's `verified` line for that file.

Last, it checks each stored file that the backup names against the copies
in the `files/sha256/` beside FILE, where the backup service and the pull
leave them, mounted read-only into the container. Each must be there and
hash to its name. It prints `FILE: F files named, all present and whole`,
or lists each file missing or damaged, and each name that isn't a SHA-256,
and fails. It also fails when the
backup names files and no `files/sha256/` sits beside FILE.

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
`:release` too. A stack deployed from this repository reads its stack file
from `main`, so a change to it reaches production at the next update, before
any release. A stack deployed from your own copy changes only when you change
the copy.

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

Pin the PostgreSQL major version. Migrations only run forward: reverting the
image does not undo them. The way back from a bad migration is the newest
backup taken before it, restored as above with the release before it
pinned. A stack that follows `:release` upgrades without waiting for a
backup, so that one can be up to a day old.
