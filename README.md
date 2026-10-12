# Shadetree

An open home for your garage.

Shadetree is a self-hosted vehicle and fleet management platform for people who
take pride in keeping things in good order. Know what you own, what has been
done, and what needs attention next. Your garage, your records, your
infrastructure.

## Status

Design and bootstrap stage. There is no executable service, database schema,
container image, web UI, or native client yet. Phase 1 is a hardened,
internet-facing Go service with built-in and OIDC authentication, a minimal
permission-checked API, and verified production operations. Vehicle workflows
follow. See the [phase-1 scope](docs/design.md#phase-1-public-service-foundation).

## Start here

Browse the [documentation](docs/README.md), or choose a guide below.

- **Understand the project:** [Overview](docs/overview.md) explains the intended
  experience, who it is for, and how we will build it in layers.
- **Install and operate:** [Installation guide](docs/install.md) explains current
  readiness and the intended deployment, storage, and maintenance model.
- **Evaluate the codebase:** [Design and project fit](docs/design.md) covers
  technology choices, data boundaries, security, integrations, and development
  practices. It distinguishes current contents from future implementation.

## Development

With Git, [just](https://github.com/casey/just), a Go installation that supports
toolchain selection, cgo enabled on a
[Go race-detector-supported host](https://go.dev/doc/articles/race_detector), and
a working C compiler on non-macOS systems, run:

```sh
just ci
```

The gate pins the Go toolchain from `go.mod` and checks formatting, modules,
lint, race tests, vulnerabilities, and Linux amd64/arm64 builds. Development tools
are isolated from the standard-library-only application module. `just version`
builds the bootstrap command and reports its build identity; it does not start a
service. See [development and release direction](docs/design.md#development-and-release-direction)
for details.

## License

Copyright 2026 Nugget McNett and Shadetree contributors.
Licensed under the [Apache License, Version 2.0](LICENSE).
