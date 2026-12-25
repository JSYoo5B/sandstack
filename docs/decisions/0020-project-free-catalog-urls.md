# ADR 0020: Project-Free Catalog URLs

## Status

Accepted. Replaces the project ID in the Compute and Block Storage catalog
URLs of [ADR 0004](0004-service-url-layout.md).

## Context

ADR 0004 put the project ID at the end of the Compute and Block Storage
catalog URLs. Keystone leaves such an endpoint out of the catalog of a token
without a project, so clients with a system- or domain-scoped token could not
discover either service. Nova and Cinder serve their routes with and without
the project ID, and DevStack registers both endpoints without it.

## Decision

- The catalog lists `/compute/v2.1` and `/volume/v3`, as [DevStack's Nova
  endpoint] and [DevStack's Cinder endpoint] do.
- Both services keep serving the same routes under
  `/compute/v2.1/{project_id}` and `/volume/v3/{project_id}`.
- The bootstrap entries are templates like any other endpoint, so an
  administrator can add `$(project_id)s` back through the Identity API.

## Consequences

- System- and domain-scoped tokens find Compute and Block Storage in their
  catalog. The policies of each service still decide what they may do.
- Links in responses omit the project ID, because Nova and Cinder add it only
  when the request URL has it.
- Access rules of application credentials that name a path with the project
  ID no longer match requests sent to the catalog URL.

[DevStack's Nova endpoint]: https://opendev.org/openstack/devstack/src/commit/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/nova#L404-L407
[DevStack's Cinder endpoint]: https://opendev.org/openstack/devstack/src/commit/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/cinder#L482-L485
