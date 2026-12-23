# ADR 0014: Share Fixtures for Compute Share Attachments

## Status

Accepted.

## Context

Compute microversion 2.97 attaches Manila shares to servers. Nova reads a
share's project, visibility, status, protocol, and export location, and
creates, reads, and removes its access rules. It needs no other part of the
Shared File Systems API, and SandStack implements none of it
([ADR 0008](0008-implementation-scope.md)).

## Decision

- Shares are fixtures created, shown, and removed through `/_sandstack`
  controls under the SandStack administrator token. A reset removes them.
- The fixtures keep only what Nova reads and the access rules Nova creates.
- They live in their own domain and application packages, which Compute uses
  through an interface ([ADR 0005](0005-layered-architecture.md)).
- The catalog advertises no share service and no Manila API is served.

## Consequences

- A fixture is enough to test Nova's share attachments, including refusals
  that depend on a share's state.
- Clients cannot create or manage shares through an OpenStack API, so test
  setup against SandStack differs from setup against a cloud with Manila.
- A Shared File Systems service, if implemented, would supersede this record.
