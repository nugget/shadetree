# Running Shadetree

The rewrite has a loopback-only fleet API for development. The image still
prints the build identity and exits by default. Do not deploy this branch
or point it at an existing installation.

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

Use a fresh PostgreSQL 19 development database and synthetic records.
Run `just build` to create `dist/shadetree`. Supply connection settings as
private `postgres://` or `postgresql://` URLs with an explicit username,
host and database. Keep credentials out of shell history and logs.

1. Set `SHADETREE_ADMIN_DATABASE_URL` for the archive owner. Run
   `dist/shadetree migrate`. This installs the
   [archive schema](../internal/database/migrations/0001_archive.sql)
   without creating accounts or sample vehicles.
2. Create a separate PostgreSQL login named `fleet_reader` with no owner
   privileges. Configure its password privately. In the new database, run
   the following as the owner to grant access and add a synthetic local
   account and vehicle.

   ```sql
   GRANT USAGE ON SCHEMA public TO fleet_reader;
   GRANT SELECT (version, name) ON public.schema_migrations TO fleet_reader;
   GRANT SELECT (id, is_admin, disabled) ON public.users TO fleet_reader;
   GRANT SELECT (token_hash, user_id, revoked, expires)
       ON public.api_tokens TO fleet_reader;
   GRANT SELECT (id, display_name, vehicle_type, make, model, "trim",
                 model_year, odometer_unit, deleted, retired_on)
       ON public.vehicles TO fleet_reader;
   INSERT INTO public.users (username) VALUES ('operator');
   INSERT INTO public.vehicles (display_name) VALUES ('Example');
   ```

3. Run `dist/shadetree token issue operator workshop` in a private terminal.
   The JSON result includes `id` for revocation and `token` for the client.
   This is the only time the secret is shown. Save both privately. Supply
   an optional final RFC 3339 expiration instant for temporary access.
   Omit it for no scheduled expiration. If output fails after issuance,
   use the ID from the diagnostic to revoke the credential.
4. Unset `SHADETREE_ADMIN_DATABASE_URL` for the server. Set
   `SHADETREE_DATABASE_URL` for `fleet_reader` and run `dist/shadetree serve`.
   It checks the migration history and read permissions before listening
   on `127.0.0.1:8080`. To change that address, set `SHADETREE_LISTEN` to a
   loopback IP and port. The service speaks plain HTTP for local testing.
5. Request `GET http://127.0.0.1:8080/api/v1/vehicles` with one
   `Authorization: Bearer <token>` header. Keep the token out of URLs.
   See the [fleet response](design.md#fleet-api). Use Ctrl-C to stop.

To withdraw access, run `dist/shadetree token revoke ID` with the owner
URL in the administration environment. Use the credential's UUID. Revoked
tokens remain in the archive. Issue a new one to restore access.
