#!/bin/sh
# First boot of a fresh, dedicated PostgreSQL container only. Keep the
# bootstrap superuser in PostgreSQL. Shadetree receives just the app login.
set -eu
: "${SHADETREE_DB_PASSWORD:?set the Shadetree login password}"
case "$SHADETREE_DB_PASSWORD" in
    *[[:cntrl:]]*) echo "Use a single-line database password" >&2; exit 1 ;;
esac

psql -X --set ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
BEGIN;
CREATE ROLE shadetree_owner NOLOGIN;
CREATE ROLE shadetree LOGIN;
GRANT shadetree_owner TO shadetree WITH INHERIT FALSE, SET TRUE;
COMMIT;
CREATE DATABASE shadetree OWNER shadetree_owner;
SQL

# Let psql send a verifier instead of putting the password in SQL or argv.
printf '%s\n' "$SHADETREE_DB_PASSWORD" "$SHADETREE_DB_PASSWORD" |
    psql -X --set ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
        --command '\password shadetree'
