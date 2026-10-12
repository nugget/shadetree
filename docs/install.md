# Install and operate Shadetree

## Can I install it today?

Not yet. Shadetree is at the design and bootstrap stage: there is no executable
service, container image, deployment bundle, or supported installation procedure.
The repository's `just ci` command validates the Go development foundation; it
does not start a service. The bootstrap command only reports build identity.

This page describes the intended operator experience. Versioned installation
steps and deployment artifacts will arrive with the first runnable service.

Phase 1 targets an internet-facing installation on the production Portainer host.
It must demonstrate both sign-in methods, a minimal authorized API, persistence,
backup/restore, and a controlled update before vehicle workflows are added. See
the [phase-1 scope](design.md#phase-1-public-service-foundation).

## Choose a deployment shape

The deployment direction is a containerized Go service behind Traefik for HTTPS,
orchestrated through a Portainer service repository. Two PostgreSQL options
are planned:

- **Bundled database:** separate application and private PostgreSQL containers in
  one stack, suitable for an appliance-style installation.
- **Existing database:** connect Shadetree to an existing PostgreSQL server.

Users reach the service over public HTTPS through Traefik. The application and
bundled database should have no published host ports. The application joins the
private Traefik network and reaches PostgreSQL through a private database network
or configured private endpoint. Off-host database connections require
certificate-verified TLS. A full appliance database lifecycle can follow the
first production deployment.

## Accounts and credentials

Phase 1 includes built-in passwords plus TOTP/recovery codes and external
OpenID Connect sign-in, with Authelia as the first interoperability target. An
installation can enable either method or both; the production acceptance run
exercises both. Configure the Authelia OIDC client to require two-factor
sign-in, separately from reverse-proxy access rules.

Privileged operator commands will provision the first owner, accounts, garage
memberships, and verified external identities, and handle emergency recovery.
There will be no default password, open signup, or self-service password/factor
reset endpoint. Password-plus-recovery-code login remains available.
Detailed command syntax and procedures will arrive with implementation.

Supply secrets separately from committed configuration. Database migration
ownership and ordinary application access use separate roles; do not give the
serving process migration-owner credentials. Local TOTP seeds use a separately
supplied encryption key, which must be included in the protected recovery plan.
Detailed account and permission boundaries are described in the
[design guide](design.md#security-from-the-first-executable-layer).

## Preserve records and media

Database storage must survive container replacement. When media features arrive,
managed files must also live in durable storage, and recovery must restore the
database records and their files together.

Phase 1 must verify an isolated restore of accounts, memberships, authentication
state, and the key material needed for local TOTP. Restoring the database alone
is insufficient if its MFA secrets can no longer be decrypted. Verify sign-in
and garage access after restoration.

An older backup can also restore revoked sessions and consumed recovery codes.
Before reopening public access, invalidate restored sessions, pending
authentication transactions, and old recovery codes; review account/membership
changes since the backup. Issue replacement recovery codes through the privileged
operator procedure. The restore procedure must not make consumed authentication
codes reusable. The supported backup procedure, storage layout, and recovery
tasks will be delivered with the layers they protect.

## Maintain the installation

Pin a supported PostgreSQL major version and tested container images. Phase 1
must demonstrate a controlled application update and document its compatibility
and rollback boundary. Reverting the application image does not reverse schema
changes. Updates need a controlled process, including migrations and recovery.
PostgreSQL major-version upgrades require explicit data migration; see the
[PostgreSQL upgrade guide](https://www.postgresql.org/docs/current/upgrading.html).
Appliance lifecycle tasks will be built with the deployment layer.

Site-specific Traefik labels, secrets, networks, and volume bindings belong in
the deployment repository.

## Read next

- [Overview](overview.md) for the intended product experience.
- [Design and project fit](design.md) for implementation and security direction.
- [Project README](../README.md) for repository status and entry points.
