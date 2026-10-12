# Install and operate Shadetree

## Can I install it today?

Not yet. Shadetree is at the design and bootstrap stage: there is no executable
service, container image, deployment bundle, or supported installation procedure.
The repository's `just ci` command validates the Go development foundation; it
does not start a service. The bootstrap command only reports build identity.

This page describes the intended operator experience. Versioned installation
steps and deployment artifacts will arrive with the first runnable service.

## Choose a deployment shape

The deployment direction is a containerized Go service behind Traefik for HTTPS,
orchestrated through the Portainer deployment repository. Two PostgreSQL options
are planned:

- **Bundled database:** separate application and private PostgreSQL containers in
  one stack, suitable for an appliance-style installation.
- **Existing database:** connect Shadetree to an existing PostgreSQL server.

The application and bundled database should have no published host ports. The
application joins the private Traefik network and reaches PostgreSQL through a
private database network or configured private endpoint. Off-host database
connections require certificate-verified TLS.

## Accounts and credentials

An installation will be able to use built-in accounts, external OpenID Connect
sign-in, or both, with Authelia as the first interoperability target. First-owner
provisioning and recovery are still being designed; there will be no default
password or open registration by default.

Supply secrets separately from committed configuration. Database migration
ownership and ordinary application access use separate roles. Detailed account
and permission boundaries are described in the
[design guide](design.md#security-from-the-first-executable-layer).

## Preserve records and media

Database storage must survive container replacement. When media features arrive,
managed files must also live in durable storage, and recovery must restore the
database records and their files together.

Backup and restore behavior must be verified before a release is ready for
vehicle records. The supported backup procedure, storage layout, and recovery
tasks will be delivered with the layers they protect.

## Maintain the installation

Pin a supported PostgreSQL major version and tested container images. Updates
need a controlled process, including application migrations and recovery.
PostgreSQL major-version upgrades require explicit data migration; see the
[PostgreSQL upgrade guide](https://www.postgresql.org/docs/current/upgrading.html).
Appliance lifecycle tasks will be built with the deployment layer.

Site-specific Traefik labels, secrets, networks, and volume bindings belong in
the deployment repository.

## Read next

- [Overview](overview.md) for the intended product experience.
- [Design and project fit](design.md) for implementation and security direction.
- [Project README](../README.md) for repository status and entry points.
