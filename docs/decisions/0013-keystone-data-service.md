# ADR 0013: Keystone as a Complete Data Service

## Status

Accepted. Supersedes [ADR 0012](0012-runtime-fixture-identities.md).
Refines the scope in [ADR 0008](0008-implementation-scope.md) for Identity.

## Context

Identity grew one scenario at a time under ADR 0008. It serves fixture
members: password, token, and application credential authentication, the
catalog, self reads, and EC2 and application credentials. Every
administrative route either returns a fixed `403` or is not routed. Fixture
users, projects, and the single `member` grant live in a list inside the
Identity service, and ADR 0012 adds more through a `/_sandstack` control
that forbids extra domains, roles, assignments, and hierarchy.

Keystone, unlike Compute or Networking, keeps only data: domains, projects,
users, groups, roles, assignments, catalog records, credentials, trusts,
and limits. Its behavior follows from that data and a fixed default
policy. Building it one downstream scenario at a time leaves the fixture
model as a parallel identity system that the API cannot see or change, and
downstream tests that manage identities cannot run against SandStack at
all. Keystone's own bootstrap (`keystone-manage bootstrap`) shows how
initial identities become ordinary resources: it creates the default
domain, the standard roles and their implications, an admin project and
user with project and system grants, and the identity catalog entry, all
through the same managers the API uses.

## Decision

### Scope

- Identity targets the Keystone v3 data API as a whole: every route whose
  behavior is defined by Keystone's stored state and default policy at the
  pinned upstream revision ([ADR 0011](0011-upstream-baseline.md)). This
  replaces the one-scenario-at-a-time rule of ADR 0008 for Identity only.
- Work proceeds in independent units, each named after a resource group of
  the Keystone API reference rather than a downstream test. Each unit
  states its routes, its policy rules, and its source pin, and is verified
  under [ADR 0009](0009-verification-policy.md): Gophercloud flows where
  Gophercloud has a client, raw HTTP checks derived from the Keystone
  source and API reference otherwise, and a reference run when the source
  is ambiguous.
- Authorization follows Keystone's default policy rules, copied as rule
  strings from the pinned source and evaluated by an oslo.policy-compatible
  evaluator against the token's user, scope, and effective roles,
  including the order in which Keystone enforces policy and looks up the
  target. Custom policy files are not supported.
- The catalog continues to advertise only implemented services.
  Fault injection for Identity remains scenario-driven under ADR 0008.

### Bootstrap and fixtures

- At startup and on every sandbox reset, SandStack runs a bootstrap
  equivalent to `keystone-manage bootstrap` through the Identity
  application service, with the same validation and storage the API uses:
  the `default` domain, the roles `admin`, `manager`, `member`, `reader`,
  and `service` with Keystone's implications, an `admin` project, an
  `admin` user with `admin` on that project and on the system, `RegionOne`,
  and catalog services and endpoints for the implemented services.
- The bootstrap then creates the primary fixture from the existing
  configuration as ordinary resources: a project and a user in the
  `default` domain and a `member` grant on that project.
- A `/_sandstack` control authenticated by the SandStack administrator
  token issues a Keystone token for the bootstrap admin, scoped to the
  admin project or to the system. SandStack is a test tool, so this
  control is the supported way for a test to obtain cloud administrator
  privileges. SandStack does not manage further control identities or
  rotate the administrator token.
- The bootstrap admin's password comes from an optional environment
  setting, for clients that must authenticate by password. Without it the
  bootstrap admin exists without a password, as Keystone allows.
- `/_sandstack/identity/fixtures` is removed. Additional projects, users,
  and grants are created through the Keystone API by an identity that
  policy allows, such as the bootstrap admin. The primary fixture remains
  configuration for the bootstrap.

### State and determinism

- Identity state stays in memory behind narrow, operation-oriented
  repositories ([ADR 0005](0005-layered-architecture.md)). A durable store
  remains undecided.
- Bootstrap resources keep fixed IDs, so a reset restores identical IDs
  for the default domain, standard roles, admin project and user, primary
  fixture, region, services, and endpoints. Every resource created at
  runtime takes its ID from an injected generator, and every timestamp
  (token issue and expiry, trust and credential expiry, password expiry,
  revocation events) from the injected clock
  ([ADR 0006](0006-runtime-determinism.md)).
- Lists return resources in creation order. Keystone does not promise an
  order, so verification compares them as sets.
- A reset discards every runtime-created Identity resource and every
  token, then reruns the bootstrap. Deleting a user, project, group, role,
  or assignment invalidates the tokens whose user, scope, or roles depend on
  it, as Keystone's revocation does. Service resources owned by a deleted
  project stay in place, unreachable by any token.

### Out of scope

- Authentication that needs an external system: federated `mapped`
  authentication, SAML2 and OpenID Connect protocols, WebSSO, Keystone as a
  SAML identity provider, `external` (`REMOTE_USER`) authentication, and
  OAuth2 `tls_client_auth`.
- LDAP and other identity drivers, and the driver behavior behind domain
  configurations. Stored domain configuration documents are data and are
  in scope.
- Notifications, token caching, and Keystone's token formats. Tokens stay
  opaque.

## Consequences

- Downstream tests can create and manage domains, projects, users, groups,
  roles, and grants through the Keystone API, and the same test code runs
  against a real cloud.
- Domain, system, and admin tokens become possible. Other services still
  derive only the token's project and user, so they treat an admin token
  as a member of its project until each service adopts role-aware policy
  through the shared policy evaluator. Guides record this omission until
  administrator privileges hold across the cloud.
- The fixed `403` refusals, the fixture list inside the Identity service,
  and the fixture control are removed. Clients of the control, including
  the conformance harness's second identity on SandStack, obtain an admin
  token from the control and create their identities through the Keystone
  API.
- Conformance runs need an admin identity on the reference cloud for
  administrative units, and those units create and remove uniquely named
  resources there. Member-only scenarios keep refusing admin identities.
- Identity grows by the size of the Keystone API. Each unit carries its
  own source pin and evidence, so units can land in any order once the
  shared foundation exists.
- The environment configuration stays within
  [ADR 0007](0007-dependency-policy.md).
