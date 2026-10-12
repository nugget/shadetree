set shell := ["sh", "-eu", "-c"]

default:
    @just --list

# Documentation-only gate; application checks arrive with the service.
check:
    @test -s README.md
    @test -s LICENSE
    @test -s docs/README.md
    @test -s docs/overview.md
    @test -s docs/install.md
    @test -s docs/design.md
    @git diff --check
    @git diff --cached --check
    @if git rev-parse --verify HEAD >/dev/null 2>&1; then git show --format= --check HEAD; fi

ci: check
