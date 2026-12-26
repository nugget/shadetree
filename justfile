set shell := ["sh", "-eu", "-c"]
set quiet

# go.mod is the single source for the exact local and CI toolchain.
export GOTOOLCHAIN := "go" + `awk '$1 == "go" { print $2 }' go.mod`
export GOWORK := "off"
export GOFLAGS := "-mod=readonly"

golangci := "go tool -modfile=tools/golangci-lint/go.mod golangci-lint"

# Local PostgreSQL for development and integration tests, on loopback only.
# The volume's name carries the major version because a data directory only
# opens with the major version that wrote it; a new major starts empty.
db_container := "shadetree-postgres"
db_volume := "shadetree-postgres19-data"
# Dependabot updates the PostgreSQL images in Compose. Check the major
# and digest before using the image in shell commands or touching a volume.
postgres := `awk '$1 == "image:" && $2 ~ /^postgres:/ { print $2; exit }' deploy/compose.yaml`
db_image := if postgres =~ '^postgres:19[.][0-9]+-alpine@sha256:[0-9a-f]{64}$' { postgres } else { error("Expected a pinned PostgreSQL 19 Alpine image in deploy/compose.yaml") }
db_port := "55432"

dev_compose := "docker compose --env-file .env.dev -f deploy/compose.dev.yaml -p shadetree-ui"

default:
    just --list

# Rebuild and migrate the local workshop, keeping local data.
dev: _dev-build
    {{dev_compose}} up -d --wait --wait-timeout 120 --no-build --pull never

# Replace local data from the configured source before running this branch.
dev-clone: _dev-build
    scripts/dev-clone .env.dev shadetree-ui
    {{dev_compose}} up -d --wait --wait-timeout 120 --no-build --pull never

_dev-build:
    {{dev_compose}} config --quiet
    if ! docker image inspect shadetree-preview:local-ui-amd64 shadetree-preview:local-ui-arm64 shadetree-preview:local-ui >/dev/null 2>&1; then just dev-preview; fi
    scripts/build-image Dockerfile shadetree:local-ui
    {{dev_compose}} up -d --wait --wait-timeout 60 postgres

# Rebuild the private renderer after decoder changes.
dev-preview:
    scripts/build-image Dockerfile.preview shadetree-preview:local-ui

# Remove only the local UI project.
dev-down:
    {{dev_compose}} down

# Repository documents and whitespace, retained from the bootstrap gate.
check:
    test -s README.md
    test -s LICENSE
    test -s AGENTS.md
    test -s docs/install.md
    test -s docs/design.md
    test -s docs/release-checklist.md
    git diff --check
    git diff --cached --check
    if git rev-parse --verify HEAD >/dev/null 2>&1; then git show --format= --check HEAD; fi

# Some npm packages ship Go source. Go's ./... skips _web, but gofmt
# walks the filesystem directly, so keep it out of node_modules too.
fmt:
    find . -name node_modules -prune -o -type f -name '*.go' -exec "$(go env GOROOT)/bin/gofmt" -w {} +

fmt-check:
    #!/bin/sh
    set -eu
    files=$(find . -name node_modules -prune -o -type f -name '*.go' -exec "$(go env GOROOT)/bin/gofmt" -l {} +)
    if [ -n "$files" ]; then
        printf 'Go files need formatting:\n%s\n' "$files" >&2
        exit 1
    fi

# Checks report required changes without modifying the working tree.
mod-tidy-check:
    go mod tidy -diff
    go -C tools/golangci-lint mod tidy -diff
    go -C tools/govulncheck mod tidy -diff

mod-verify:
    go mod verify
    go -C tools/golangci-lint mod verify
    go -C tools/govulncheck mod verify

# Explicit maintenance command; tool dependency graphs stay separate.
tools-tidy:
    go -C tools/golangci-lint mod tidy
    go -C tools/govulncheck mod tidy

lint-config-check:
    {{golangci}} config verify

lint:
    {{golangci}} run ./...

vet:
    go vet ./...

# Start (or reuse) the PostgreSQL 19 container and wait until it accepts
# connections. Data persists in a named volume until `just db-destroy`.
db-up:
    #!/bin/sh
    set -eu
    docker version --format "{{{{.Server.Version}}" >/dev/null
    # Recreate the container when the pinned image changes; the volume stays.
    if docker container inspect {{db_container}} >/dev/null 2>&1; then
        image=$(docker container inspect --format '{{{{.Config.Image}}' {{db_container}})
        if [ "$image" != "{{db_image}}" ]; then
            docker rm --force {{db_container}} >/dev/null
        fi
    fi
    if ! docker container inspect {{db_container}} >/dev/null 2>&1; then
        docker run --quiet --detach --name {{db_container}} \
            --env POSTGRES_USER=shadetree \
            --env POSTGRES_PASSWORD=shadetree \
            --env POSTGRES_DB=shadetree \
            --publish 127.0.0.1:{{db_port}}:5432 \
            --volume {{db_volume}}:/var/lib/postgresql \
            {{db_image}} >/dev/null
    elif [ "$(docker container inspect --format '{{{{.State.Running}}' {{db_container}})" != true ]; then
        docker start {{db_container}} >/dev/null
    fi
    tries=0
    until docker exec {{db_container}} pg_isready --quiet --host 127.0.0.1 --username shadetree --dbname shadetree; do
        tries=$((tries + 1))
        if [ "$tries" -ge 60 ]; then
            echo "PostgreSQL did not become ready in {{db_container}}" >&2
            docker logs --tail 20 {{db_container}} >&2
            exit 1
        fi
        sleep 1
    done

# Stop and remove the container, keeping its data volume.
db-down:
    docker version --format "{{{{.Server.Version}}" >/dev/null
    if docker container inspect {{db_container}} >/dev/null 2>&1; then docker rm --force {{db_container}} >/dev/null; fi

# Remove the container and its data volume.
db-destroy: db-down
    if docker volume inspect {{db_volume}} >/dev/null 2>&1; then docker volume rm {{db_volume}} >/dev/null; fi

# Race detection and coverage in one run; tests are never served from cache.
# At most four packages, each running four tests at once, as on a four-core
# CI runner: each test holds up to five connections, and the test server
# allows 100, which a many-core machine's default parallelism exhausts.
# Run the browser workflow once, in browser-check, even with a local override.
test: db-up
    SHADETREE_TEST_CHROME='' go test -race -count=1 -p 4 -parallel 4 -timeout=5m -coverprofile=coverage.out ./...

# Install once per just invocation. The application has no npm build step.
_web-tools:
    npm --prefix tools/_web ci --include=dev --engine-strict --ignore-scripts --no-audit --no-fund

# Check browser modules, test scripts and the embedded stylesheets.
web-lint: _web-tools
    tools/_web/node_modules/.bin/eslint --config tools/_web/eslint.config.mjs --max-warnings 0 internal/api/app internal/api/signin scripts/browser/*.mjs tools/_web/*.mjs
    tools/_web/node_modules/.bin/stylelint --config tools/_web/stylelint.config.mjs --max-warnings 0 'internal/api/{app,signin}/**/*.css'

# Test browser rules with a known locale and time zone.
web-test:
    LANG=en_US.UTF-8 TZ=America/Los_Angeles node --test tools/_web/*.test.mjs

# Exercise the embedded pages using a disposable profile and virtual passkey.
browser-check chrome=(env("SHADETREE_TEST_CHROME", "")) area="": _web-tools db-up
    #!/bin/sh
    set -eu
    chrome={{quote(chrome)}}
    if [ -z "$chrome" ]; then
        for candidate in google-chrome chromium chromium-browser \
            '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' \
            '/Applications/Chromium.app/Contents/MacOS/Chromium'; do
            if command -v "$candidate" >/dev/null 2>&1; then
                chrome=$candidate
                break
            fi
        done
    fi
    if [ -z "$chrome" ] || ! command -v "$chrome" >/dev/null 2>&1; then
        echo 'Install Chrome or Chromium, or set SHADETREE_TEST_CHROME to its executable.' >&2
        exit 1
    fi
    "$chrome" --version
    # Exercise About with the same build stamps a published image supplies.
    pkg=github.com/nugget/shadetree/internal/buildinfo
    SHADETREE_TEST_CHROME="$chrome" SHADETREE_TEST_AREA={{quote(area)}} scripts/require-test TestBrowserWorkflow \
        go test -race -count=1 -timeout=7m -ldflags "\
            -X $pkg.Version=v1.2.3-4-g0123456 -X $pkg.Revision=0123456789abcdef0123456789abcdef01234567 \
            -X $pkg.Branch=main -X $pkg.Source=https://forge.example.test/owner/shadetree" ./internal/api

# Run just one workflow with the same setup as the full browser gate.
browser-area area: (browser-check (env("SHADETREE_TEST_CHROME", "")) area)

# Regenerate typed SQL bindings without compiling the store.
bindings:
    go test ./internal/store/bindgen -run '^TestBindings$' -args -update-bindings

# Refresh the embedded reference from Go types and route permissions.
openapi:
    go test ./internal/api -run '^TestOpenAPISchemas$' -args -update-openapi

# Build the scanner for the host before selecting source-analysis targets.
_vuln-tool:
    mkdir -p dist/tools
    go build -modfile=tools/govulncheck/go.mod -o dist/tools/govulncheck golang.org/x/vuln/cmd/govulncheck

# Scan both production platforms, including platform-specific standard library.
vuln: _vuln-tool
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 dist/tools/govulncheck ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 dist/tools/govulncheck ./...

# Build the local command, stamped with this checkout's identity: the version
# from scripts/describe, the commit, the branch (none when HEAD is detached),
# the time, user@host and origin's web address from scripts/source-url. See
# internal/buildinfo. No stamped value holds whitespace, so the -X fields go
# unquoted, where a quote in a value, such as a branch name's apostrophe,
# cannot end them early.
build:
    #!/bin/sh
    set -eu
    mkdir -p dist
    pkg=github.com/nugget/shadetree/internal/buildinfo
    CGO_ENABLED=0 go build -trimpath -buildvcs=true -ldflags "\
        -X $pkg.Version=$(scripts/describe) -X $pkg.Revision=$(git rev-parse HEAD) \
        -X $pkg.Branch=$(git branch --show-current) \
        -X $pkg.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ) -X $pkg.BuildUser=$(id -un)@$(hostname -s) \
        -X $pkg.Source=$(scripts/source-url)" \
        -o dist/shadetree ./cmd/shadetree

version: build
    dist/shadetree version

# Build both Linux architectures and tag the host variant for Compose.
image: preview-image
    scripts/build-image Dockerfile shadetree:dev

preview-image:
    scripts/build-image Dockerfile.preview shadetree-preview:dev

# Exercise each renderer in its matching runtime with the same limits as Compose.
preview-check: preview-image
    #!/bin/sh
    set -eu
    for arch in amd64 arm64; do
        mkdir -p "dist/linux-$arch"
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -o "dist/linux-$arch/preview.test" ./cmd/shadetree-preview
        scripts/require-test TestNativeRenderer \
            docker run --rm --platform "linux/$arch" --network none --read-only --cap-drop ALL \
            --security-opt no-new-privileges:true --pids-limit 128 --cpus 2 --memory 1g --memory-swap 1g \
            --tmpfs /tmp:rw,noexec,nosuid,nodev,size=256m \
            --mount "type=bind,src=$PWD/dist/linux-$arch/preview.test,dst=/test,readonly" \
            --entrypoint /test -e SHADETREE_TEST_RENDERER=1 "shadetree-preview:dev-$arch"
    done

# A broken Dockerfile should fail the gate, not a release, and the Go image
# it builds with must match go.mod.
# Verify the actual executable as well as the image platform.
image-check:
    #!/bin/sh
    set -eu
    want=$(awk '$1 == "go" { print $2 }' go.mod)
    if ! grep -Eq "^FROM --platform=[$]BUILDPLATFORM golang:${want}-alpine@sha256:[0-9a-f]{64} " Dockerfile; then
        echo "Dockerfile must build with golang:${want}-alpine, pinned by digest, to match go.mod" >&2
        exit 1
    fi
    test "$(grep '^FROM --platform=' Dockerfile)" = "$(grep '^FROM --platform=' Dockerfile.preview)"
    scripts/build-image Dockerfile shadetree:dev
    for arch in amd64 arm64; do
        info=$(docker run --rm --network none --platform "linux/$arch" "shadetree:dev-$arch" version)
        printf '%s\n' "$info" | grep -Fq "\"platform\":\"linux/$arch\""
    done

# Both stacks must use the PostgreSQL image that the tests run against.
compose-check:
    #!/bin/sh
    set -eu
    if [ "$(grep -Fxc '    image: {{db_image}}' deploy/compose.yaml)" != 2 ]; then
        echo "deploy/compose.yaml must run {{db_image}} for postgres and backup, as the tests do" >&2
        exit 1
    fi
    env_file=$(mktemp)
    trap 'rm -f "$env_file"' EXIT
    printf '%s\n' SHADETREE_IMAGE=shadetree:dev POSTGRES_PASSWORD=compose-check \
        SHADETREE_TIMEZONE=UTC TRAEFIK_HOSTNAME=shadetree.invalid \
        TRAEFIK_CERTRESOLVER=compose-check SHADETREE_EDGE_NETWORK=compose-check \
        SHADETREE_BACKUP_DIR=/srv/shadetree/backups > "$env_file"
    docker compose --project-name compose-check --file deploy/compose.yaml --env-file "$env_file" config --quiet
    grep -Fqx '    image: {{db_image}}' deploy/compose.rewrite.yaml
    echo SHADETREE_DB_PASSWORD=archive-check >> "$env_file"
    docker compose --project-name archive-check --file deploy/compose.rewrite.yaml --env-file "$env_file" config --quiet
    printf '%s\n' DEV_HOSTNAME=garage.invalid \
        DEV_EDGE_NETWORK=compose-check DEV_CERTRESOLVER=compose-check >> "$env_file"
    export DEV_SOURCE_DATABASE_URL=source-sentinel DEV_DATABASE_URL=legacy-sentinel
    rendered=$(mktemp)
    trap 'rm -f "$env_file" "$rendered"' EXIT
    docker compose -p shadetree-ui --file deploy/compose.dev.yaml --env-file "$env_file" config --format json > "$rendered"
    node -e '
      const assert = require("node:assert/strict");
      const config = require("node:fs").readFileSync(process.argv[1], "utf8");
      assert.doesNotMatch(config, /source-sentinel|legacy-sentinel/);
      const {services, networks} = JSON.parse(config);
      assert.deepEqual(services.shadetree.command, ["start"]);
      const url = new URL(services.shadetree.environment.SHADETREE_DATABASE_URL);
      assert.equal(url.hostname, "postgres.shadetree-ui_database");
      assert.equal(url.pathname, "/shadetree");
      assert.equal(networks.database.internal, true);
      assert.deepEqual(Object.keys(services.postgres.networks), ["database"]);
      assert.equal(services.postgres.ports, undefined);
    ' "$rendered"
    bash -n scripts/dev-clone
    node --check scripts/dev-dump.mjs
    node --check scripts/dev-identity.mjs
    sh -n scripts/check-install

# Exercise first boot, authenticated writes and disaster recovery locally.
install-check: compose-check image
    scripts/check-install

# Restore a legacy backup that the example stack wrote into a throwaway PostgreSQL
# container, as docs/install.md's restore does, then print each table's row
# count and the row and table totals that the backup service logged for it.
# Last, check each stored file that the backup names in the files/sha256/
# beside it, where the backup service and the pull leave the copies: each
# must be there and hash to its name. The copies are mounted read-only.
# The restored data lives in memory only, and the container has no network.
backup-check file:
    #!/bin/sh
    set -eu
    file={{quote(file)}}
    if [ ! -f "$file" ]; then
        echo "backup-check: no such file: $file" >&2
        exit 1
    fi
    base=$(basename "$file")
    # Docker mounts a directory only by its absolute path.
    files=$(cd "$(dirname "$file")" && pwd -P)/files/sha256
    set --
    if [ -d "$files" ]; then
        set -- --mount "type=bind,source=$files,destination=/files/sha256,readonly"
    fi
    docker version --format "{{{{.Server.Version}}" >/dev/null
    name="shadetree-backup-check-$$"
    trap 'docker rm --force --volumes "$name" >/dev/null 2>&1 || true' EXIT
    # A shell can skip the EXIT trap when a signal ends it, as dash does on
    # HUP and TERM and macOS's bash does on QUIT (Ctrl-\). That would leave
    # PostgreSQL running with the restored data in memory. Exiting from these
    # traps runs it.
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 131' QUIT
    trap 'exit 143' TERM
    docker run --quiet --detach --rm --name "$name" --network none \
        --mount type=tmpfs,destination=/var/lib/postgresql "$@" \
        --env POSTGRES_USER=shadetree --env POSTGRES_PASSWORD=backup-check --env POSTGRES_DB=shadetree \
        {{db_image}} >/dev/null
    tries=0
    until docker exec "$name" pg_isready --quiet --host 127.0.0.1 --username shadetree --dbname shadetree; do
        tries=$((tries + 1))
        if [ "$tries" -ge 60 ]; then
            echo "backup-check: PostgreSQL did not start" >&2
            exit 1
        fi
        sleep 1
    done
    docker exec -i "$name" pg_restore --username shadetree --dbname shadetree --exit-on-error --single-transaction < "$file"
    sql=$(docker exec "$name" psql -AtqX --username shadetree --dbname shadetree -c "SELECT string_agg(format('SELECT %L, count(*) FROM %I.%I', c.relname, n.nspname, c.relname), ' UNION ALL ' ORDER BY c.relname) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p')")
    if [ -z "$sql" ]; then
        echo "backup-check: $file restored no tables" >&2
        exit 1
    fi
    counts=$(docker exec "$name" psql -AtqX --username shadetree --dbname shadetree -c "$sql ORDER BY 1")
    printf '%s\n' "$counts"
    printf '%s\n' "$counts" | awk -F'|' -v file="$base" \
        '$1 != "schema_migrations" { rows += $2 } NF { tables++ } END { printf "%s: %d rows in %d tables\n", file, rows, tables }'
    # The stored files that the backup names, listed as the backup service
    # lists them: the values of each bytea column whose name ends in _sha256.
    sql=$(docker exec "$name" psql -AtqX --username shadetree --dbname shadetree -c "SELECT string_agg(format('SELECT encode(%I, ''hex'') FROM %I.%I WHERE %I IS NOT NULL', a.attname, n.nspname, c.relname, a.attname), ' UNION ') FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p') AND a.attnum > 0 AND NOT a.attisdropped AND a.atttypid = 'bytea'::regtype AND a.attname LIKE '%\_sha256'")
    # The names stay in a file inside the container, so an empty one, which
    # command substitution would drop, is still counted and checked.
    count=0
    if [ -n "$sql" ]; then
        docker exec "$name" sh -c 'psql -AtqX --username shadetree --dbname shadetree -c "$1" > /tmp/named' sh "$sql"
        count=$(docker exec "$name" sh -c 'wc -l < /tmp/named' | tr -d ' ')
    fi
    if [ "$count" -gt 0 ]; then
        if [ ! -d "$files" ]; then
            echo "backup-check: $base names $count stored files, but there is no files/sha256/ beside it" >&2
            exit 1
        fi
        # Each named file that is missing or doesn't hash to its name,
        # hashed with the container's own sha256sum, and each name that
        # isn't 64 hex digits.
        gaps=$(docker exec "$name" sh -c 'while read -r d; do
            case "$d" in ""|*[!0-9a-f]*) echo "not a SHA-256: \"$d\""; continue ;; esac
            if [ "${#d}" -ne 64 ]; then echo "not a SHA-256: \"$d\""; continue; fi
            f=/files/sha256/$d
            if [ ! -f "$f" ]; then echo "missing: $d"
            elif [ "$(sha256sum < "$f" | cut -d" " -f1)" != "$d" ]; then echo "damaged: $d"
            fi
        done < /tmp/named')
        if [ -n "$gaps" ]; then
            printf '%s\n' "$gaps" >&2
            echo "backup-check: $base: $(printf '%s\n' "$gaps" | awk 'END { print NR }') of $count named files missing or damaged" >&2
            exit 1
        fi
    fi
    echo "$base: $count files named, all present and whole"

# Publish a checked main build as :latest. Pass --dry-run to check only.
[positional-arguments]
latest *args:
    scripts/latest "$@"

# Check the publishing commands without a registry or GitHub credentials.
publish-check:
    scripts/check-publish

# Preview the authored release body from HEAD without publishing anything.
release-notes version:
    scripts/release-notes {{quote(version)}} HEAD

# Only the maintainer runs this, including dry runs. See docs/release-checklist.md.
# Update Git and Go first, then sign and push a version tag on main.
release *args:
    scripts/release {{args}}

# Check a release as docs/install.md describes and print its verified image
# digest, for a stack that pins that release in SHADETREE_IMAGE.
verify-release version artifact="image":
    scripts/verify-release {{quote(version)}} {{quote(artifact)}}

# Both production architectures must remain compatible with pure-Go builds.
build-check:
    mkdir -p dist/linux-amd64 dist/linux-arm64
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=true -o dist/linux-amd64/ ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=true -o dist/linux-arm64/ ./...

# GitHub runs these groups on separate runners. Locally, share setup once.
ci: ci-go ci-web ci-images

ci-go: check publish-check compose-check fmt-check mod-tidy-check mod-verify lint-config-check vet lint test vuln build-check

ci-web: web-lint web-test browser-check

ci-images: image-check preview-check
