# ADR 0008: Implementation Scope

## Status

Accepted.

## Context

The OpenStack API surface is wider than any single downstream test needs.
SandStack needs enough real client behavior to make a failure observable and
enough control of its own state to make the same failure repeatable.

## Decision

- Implement one named downstream test scenario at a time. Identify the
  client, initial state, supported operations and versions, and observable
  result. Include the prerequisites the scenario exercises, such as
  authentication or catalog discovery.
- Implement only the behavior that serves the scenario. Advertise only
  implemented services in the catalog and document supported modes and
  material omissions beside the implementation.
- Build the normal and fault paths together when the scenario depends on
  fault injection. Use deterministic state changes with a baseline the same
  client can observe. Place HTTP test controls under `/_sandstack` with the
  dedicated administrator token from [ADR 0004](0004-service-url-layout.md).
- Start with disposable state and extend to persistence, runtime backends,
  or cross-service orchestration when a scenario needs them. Apply the
  evidence requirements in [ADR 0009](0009-verification-policy.md) to each
  advertised operation.

### Excluded services

SandStack does not implement these services:

- Object Storage (Swift). Other object stores already serve tests that need
  one, and its API is large for the value it would add here. Other services
  use it mainly as a store, such as for Image data and Block Storage backups,
  which a fake can stand in for.
- Orchestration (Heat) and other managed services built on top of the core
  ones. Few client tests need them, and each would widen what a later
  lightweight driver for Compute and the other core services has to support.

These reasons do not apply to the optional services of ADRs
[0015](0015-load-balancer.md), [0016](0016-dns.md),
[0017](0017-key-manager.md), [0018](0018-placement.md), and
[0019](0019-bare-metal.md), which stay in scope.

Judge another service by the same questions: whether a client test needs it,
whether a fake can replace its links to other services, and how much it adds
to later lightweight drivers.

## Consequences

Service coverage grows with exercised scenarios. Each addition has a
bounded contract and may include faults as soon as its baseline can be
verified.
