# Shadetree

An open home for your garage.

Shadetree is a self-hosted vehicle and fleet management platform for people who
take pride in keeping things in good order. From a daily driver to a working
fleet or a carefully restored collection, the aim is the same: know what you own,
what has been done, and what needs attention next.

Your garage, your records, your infrastructure. Independently operated garages
should eventually be able to connect through an open, explicitly authorized
federation model.

## Who Shadetree is for

The intended home is a personal garage, a shared workshop, or a carefully kept
fleet. The platform should help owners and collaborators understand the current
situation and preserve the evidence behind the vehicle's history.

## Planned experience

These are product goals, not available features:

- A fleet board for the web or workshop wall, showing vehicle readiness, current
  projects, blockers, and anticipated service.
- Collaborative work records for web and Apple clients, with notes, readings,
  photos, and video captured while work is performed.
- Maintenance planning based on recorded service and vehicle-specific schedules,
  with rich fuel and expense history.
- Parts and inventory records that connect supplies, vendors, orders, and actual
  usage to the work performed.
- Technical references and scoped analysis tools that help people understand
  their own records and guide work.

## A garage's own identity

Shadetree is the project name; each garage should have its own name and branding.
The adaptive web UI will support garage logos, colors, and imagery across phone,
tablet, desktop, and wall displays, with accessible themes and personal
appearance preferences.

## Independent hosting and integrations

PostgreSQL is the server database. An installation should support built-in
accounts, external OpenID Connect sign-in, or both; Authelia is the first external
provider target. Home Assistant integration will start with optional MQTT device
discovery for selected vehicle and garage state.

Longer term, Shadetree aims to cover the useful ground of
[Road Trip](https://darrensoft.ca/roadtrip/) and
[LubeLogger](https://github.com/hargata/lubelog), while retaining an open API and
independent hosting. Compatibility and migration tools will be separate work.
Federation will require explicit authorization and preserve private garage
records.

## What comes first

The repository contains documentation, the Apache-2.0 license, and a Go
foundation with CI and a build-identity command. There is no fleet service to
run yet.

Phase 1 establishes a hardened service on the public internet. It includes
built-in passwords with TOTP and recovery codes, Authelia/OIDC sign-in, and a
small API that proves account identity and garage permissions. Deployment,
restart persistence, backup/restore, and a controlled update must work before
we move on; this phase does not yet manage vehicles.

Vehicle records and usable fleet interfaces follow in small, validated layers.
Offline synchronization and federation will receive their own designs as those
layers arrive. The [design guide](design.md#phase-1-public-service-foundation)
defines the phase-1 boundaries and completion criteria.

## Read next

- [Install and operate Shadetree](install.md) for deployment readiness and plans.
- [Evaluate the design](design.md) for technical choices, security, and the
  detailed development sequence.
- [Project README](../README.md) for repository entry points and license.
