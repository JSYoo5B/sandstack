# ADR 0015: Optional Load Balancer Service

## Status

Proposed.

## Context

Clients of OpenStack often create load balancers next to servers and networks.
Octavia is a separate service with its own asynchronous states, and it places a
VIP port in Networking. [ADR 0008](0008-implementation-scope.md) names the
services SandStack implements, and Octavia is not among them.

## Decision

- Serve Octavia's v2 API at `/load-balancer` on the shared port
  ([ADR 0004](0004-single-api-endpoint.md)). It is off by default. Setting
  `SANDSTACK_LOAD_BALANCER` serves it and adds it to the catalog.
- The service covers load balancers, listeners, pools, members, health
  monitors, L7 policies and rules, quotas, flavors, availability zones, their
  profiles, and the providers of Octavia's default configuration with their
  capabilities. Amphora administration is left out.
- The service has its own domain, application, and API packages
  ([ADR 0005](0005-layered-architecture.md)). It reaches Networking through an
  interface with only the lookups and port operations that a VIP needs. A
  second interface looks up the Compute and Image resources that a profile names.
- A change is answered in its `PENDING_*` state and finishes before the next
  request. A `/_sandstack` control holds changes so that a test can observe the
  immutable state and then complete or fail the operation.
- No traffic is balanced. Operating statuses are those of a deployment whose
  amphorae and members all answer. `/_sandstack` controls make a member fail its
  health checks and set the counters of a listener. Statuses follow from the
  members by the rules of Octavia's health manager.
- TLS references are looked up through a third interface when the
  [Key Manager](0017-key-manager.md) is served too, and are stored unchecked
  otherwise. The service checks certificates, keys, and revocation lists with the
  standard library. A PKCS12 bundle would need a parser of its own
  ([ADR 0007](0007-dependency-policy.md)), so only its secret is looked up.

## Consequences

- Existing sandboxes keep their catalog and paths until the variable is set.
- Clients can test provisioning, refusals, cleanup, and how they handle failing
  members and usage counters, but not traffic.
- Without the Key Manager, a listener with a certificate that does not exist is
  accepted here and refused by Octavia. An unreadable PKCS12 bundle always is.
