# ADR 0012: Runtime Fixture Identities

## Status

Accepted. Supersedes [ADR 0010](0010-interim-fixture-projects.md).

## Context

Keystone exists to isolate projects. Scenarios that cross a project boundary
need more than the primary fixture: transferring a volume, sharing an image
with a member project, attaching another project's port, or being refused a
change to another project's resource. Identity API operations that create
projects and users are not implemented. SandStack administration controls
under `/_sandstack` create and remove fixture identities with the
administrator token, so these scenarios no longer need identities defined
at startup.

## Decision

- The primary fixture configured for the server remains the only identity
  defined at startup. It cannot be removed.
- Create and remove other fixture identities at runtime through
  `/_sandstack/identity/fixtures` with the administrator token. Each one is a
  user with the member role on its own project in the `Default` domain. Do
  not add domains, extra roles, role assignments, or project hierarchy
  through the control.
- Take user and project IDs from injected generators, as described in
  [ADR 0006](0006-runtime-determinism.md). User names and project names are
  unique across all fixtures, including the primary one, and a fixture
  password must differ from the administrator token.
- Removing a fixture invalidates its tokens, application credentials, and
  EC2 credentials. Its project's resources stay in place, unreachable by any
  token. A sandbox reset removes every created fixture and all
  client-created resources.
- Scope every token to the project it authenticated against. Services record
  the owning project on each resource and decide visibility and ownership
  from the token's project, not from a single seeded project.
- Do not define fixture identities through numbered environment variables.
- Identity API operations that create projects, users, and role assignments
  remain possible as later scenarios under
  [ADR 0008](0008-implementation-scope.md), verified under
  [ADR 0009](0009-verification-policy.md).

## Consequences

- Cross-project scenarios create their second identity through the control
  and receive tokens from separate fixtures.
- Created fixture IDs differ between server instances and between creations
  with the same names. Scenarios read the IDs from the control response or
  from the token.
- A scenario that resets the sandbox creates its additional fixtures again.
- Removing the numbered environment fixture variables is not a compatibility
  break, as anticipated in ADR 0010.
- The server configuration stays environment-based within
  [ADR 0007](0007-dependency-policy.md).
