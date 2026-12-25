# ADR 0018: Placement as an Optional Service Fed by Compute

## Status

Proposed.

## Context

Placement records what resource providers offer and what consumers hold. Tools
that inspect capacity, manage traits or claim resources need its API, and they
expect the compute host and its servers to appear in it. SandStack has one
virtual compute host and accepts any number of servers on it.

[ADR 0008](0008-implementation-scope.md) limits the served APIs. This record
adds one service to them.

## Decision

- Serve Placement under `/placement` on the single port
  ([ADR 0004](0004-service-url-layout.md)), with its own domain, application
  and API packages ([ADR 0005](0005-layered-architecture.md)).
- Keep the service off unless `SANDSTACK_PLACEMENT` is true. While it is off
  the catalog does not list it, its paths return `404` and Compute reports
  nothing.
- Follow Placement's default configuration at commit
  `0f8123b47fc6948164ada868907497d12da890fb`, including its policy defaults,
  and serve every microversion from `1.0` to `1.39`. Take the standard traits
  and resource classes from `os-traits` commit
  `d4ac0c177eb3fed815191c86cb3cca5eec6aee45` and `os-resource-classes` commit
  `70df84771a5df5c85fd266286a9d5660c41bb94f`.
- Let Compute describe its host and the servers on it through an interface that
  the Compute application package declares. Placement compares each report with
  the last one and writes only the difference, so inventories, traits and
  aggregates that a client changes stay.
- Derive the report from Compute's state before and after a service request,
  instead of calling Placement from each server operation. A new operation then
  needs no Placement code.
- Do not consult Placement when Compute schedules a server. A server is created
  even if Placement shows no room for it.
- Let a server claim every class that its flavor requests, whatever the capacity,
  but leave out a class of which the host has no inventory. Placement can hold
  more than the capacity after an inventory shrinks, but it cannot store an
  allocation without an inventory. A flavor that requests `PCPU` drops `VCPU`, as
  in Nova, so its servers hold no CPU while the host offers no `PCPU`.
- Return allocation candidates in creation order of the providers, so that a
  `limit` selects the same ones on every run
  ([ADR 0006](0006-runtime-determinism.md)).

## Consequences

- Clients can test provider trees, claims and generation conflicts without a
  database, and see servers hold resources.
- Tests that depend on Placement refusing a server need a real Nova and
  Placement.
- Each request to any service computes the report while Placement is enabled.
  The cost grows with the number of servers and does not exist while it is off.
- The report cannot show the states between two requests, such as the short
  double claim while a server moves.
