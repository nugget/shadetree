set shell := ["sh", "-eu", "-c"]
set quiet

# go.mod is the single source for the exact local and CI toolchain.
export GOTOOLCHAIN := "go" + `awk '$1 == "go" { print $2 }' go.mod`
export GOWORK := "off"
export GOFLAGS := "-mod=readonly"

golangci := "go tool -modfile=tools/golangci-lint/go.mod golangci-lint"

default:
    just --list

# Repository documents and whitespace, retained from the bootstrap gate.
check:
    test -s README.md
    test -s LICENSE
    test -s docs/README.md
    test -s docs/overview.md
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

# Race detection and coverage in one run; tests are never served from cache.
test:
    go test -race -count=1 -timeout=5m -coverprofile=coverage.out ./...

# Build the scanner for the host before selecting source-analysis targets.
_vuln-tool:
    mkdir -p dist/tools
    go build -modfile=tools/govulncheck/go.mod -o dist/tools/govulncheck golang.org/x/vuln/cmd/govulncheck

# Scan both production platforms, including platform-specific standard library.
vuln: _vuln-tool
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 dist/tools/govulncheck ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 dist/tools/govulncheck ./...

# Build the local command; Go embeds the source revision in build metadata.
build:
    mkdir -p dist
    CGO_ENABLED=0 go build -trimpath -buildvcs=true -o dist/shadetree ./cmd/shadetree

version: build
    dist/shadetree version

# Both production architectures must remain compatible with pure-Go builds.
build-check:
    mkdir -p dist/linux-amd64 dist/linux-arm64
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=true -o dist/linux-amd64/ ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=true -o dist/linux-arm64/ ./...

# Identical full gate for developers and GitHub Actions.
ci: check fmt-check mod-tidy-check mod-verify lint-config-check vet lint test vuln build-check
