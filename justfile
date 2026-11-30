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
db_image := "postgres:19.0-alpine@sha256:cac45fb483caee3668946088a1c0532db89d5285c28dbfeac889b4068296e06f"
db_port := "55432"

default:
    just --list

# Repository documents and whitespace, retained from the bootstrap gate.
check:
    test -s README.md
    test -s LICENSE
    test -s AGENTS.md
    test -s docs/install.md
    test -s docs/design.md
    git diff --check
    git diff --cached --check
    if git rev-parse --verify HEAD >/dev/null 2>&1; then git show --format= --check HEAD; fi

# Use the pinned formatter, not a separate Homebrew gofmt.
fmt:
    "$(go env GOROOT)/bin/gofmt" -w .

fmt-check:
    #!/bin/sh
    set -eu
    files=$("$(go env GOROOT)/bin/gofmt" -l .)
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
test: db-up
    go test -race -count=1 -timeout=5m -coverprofile=coverage.out ./...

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
# the time, and user@host. See internal/buildinfo. No stamped value holds
# whitespace, so the -X fields go unquoted, where a quote in a value, such as
# a branch name's apostrophe, cannot end them early.
build:
    #!/bin/sh
    set -eu
    mkdir -p dist
    pkg=github.com/nugget/shadetree/internal/buildinfo
    CGO_ENABLED=0 go build -trimpath -buildvcs=true -ldflags "\
        -X $pkg.Version=$(scripts/describe) -X $pkg.Revision=$(git rev-parse HEAD) \
        -X $pkg.Branch=$(git branch --show-current) \
        -X $pkg.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ) -X $pkg.BuildUser=$(id -un)@$(hostname -s)" \
        -o dist/shadetree ./cmd/shadetree

version: build
    dist/shadetree version

# Build the amd64 release image into the local Docker as shadetree:dev,
# stamped like `just build` and labeled with the base image that the
# Dockerfile's final FROM line names. Its source address is origin's, on
# whatever forge hosts it, as https://host/owner/repo, without the
# credentials that an https remote can carry.
image:
    #!/bin/sh
    set -eu
    base=$(awk '$1 == "FROM" { for (i = 2; i <= NF; i++) if ($i !~ /^--/) { ref = $i; break } } END { print ref }' Dockerfile)
    source=$(git remote get-url origin 2>/dev/null | sed \
        -e 's|^[^@/]*@\([^:/]*\):|https://\1/|' \
        -e 's|^ssh://\([^@/]*@\)\{0,1\}\([^/:]*\)\(:[0-9]*\)\{0,1\}/|https://\2/|' \
        -e 's|^https://[^@/]*@|https://|' -e 's|\.git$||')
    docker buildx build --platform linux/amd64 --load \
        --build-arg SOURCE_URL="$source" \
        --build-arg VERSION="$(scripts/describe)" \
        --build-arg REVISION="$(git rev-parse HEAD)" --build-arg BRANCH="$(git branch --show-current)" \
        --build-arg BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)" --build-arg BUILD_USER="$(id -un)@$(hostname -s)" \
        --build-arg BASE_NAME="${base%@*}" --build-arg BASE_DIGEST="${base#*@}" \
        --tag shadetree:dev .

# A broken Dockerfile should fail the gate, not a release, and the Go image
# it builds with must match go.mod.
# Build the release image without keeping it.
image-check:
    #!/bin/sh
    set -eu
    want=$(awk '$1 == "go" { print $2 }' go.mod)
    if ! grep -Eq "^FROM --platform=[$]BUILDPLATFORM golang:${want}-alpine@sha256:[0-9a-f]{64} " Dockerfile; then
        echo "Dockerfile must build with golang:${want}-alpine, pinned by digest, to match go.mod" >&2
        exit 1
    fi
    docker buildx build --platform linux/amd64 --output type=cacheonly .

# Releases are the maintainer's, from their own checkout; agents never run
# this. `just release --dry-run` only checks. See docs/design.md.
# Sign and push a version tag on main for the release workflow to publish.
release *args:
    scripts/release {{args}}

# Check a release as docs/install.md describes and print its verified image
# digest, for a stack that pins that release in SHADETREE_IMAGE.
verify-release version:
    scripts/verify-release {{version}}

# Both production architectures must remain compatible with pure-Go builds.
build-check:
    mkdir -p dist/linux-amd64 dist/linux-arm64
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=true -o dist/linux-amd64/ ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=true -o dist/linux-arm64/ ./...

# Identical full gate for developers and GitHub Actions.
ci: check fmt-check mod-tidy-check mod-verify lint-config-check vet lint test vuln build-check image-check
