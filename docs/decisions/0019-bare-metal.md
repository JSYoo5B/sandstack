# ADR 0019: Optional Bare Metal Service

## Status

Proposed.

## Context

Clients that manage physical machines through OpenStack use Ironic. Most of
their logic follows a node through a provision state machine: they ask for a
state, poll until the node arrives, and handle refusals and failures on the way.
Testing it against Ironic needs hardware or virtual machines with a management
controller. [ADR 0008](0008-implementation-scope.md) names the services
SandStack implements, and Ironic is not among them.

## Decision

- Serve Ironic's v1 API at `/baremetal` on the shared port
  ([ADR 0004](0004-service-url-layout.md)). It is off by default. Setting
  `SANDSTACK_BAREMETAL` serves it and adds it to the catalog.
- The first version covers version discovery, microversions 1.1 to 1.115,
  drivers, conductors, nodes with their history and children, shards, chassis,
  ports, port groups, allocations, volume connectors and targets, deploy
  templates, runbooks, inspection rules, and indicators. The calls of a
  deployment ramdisk are left out, and so are the introspection service and
  Nova's Ironic driver.
- Inspection rules are checked and stored but never run, because the `fake`
  inspection finds no data to apply them to. The `api-call` action of a rule
  therefore contacts nothing.
- The service has its own domain, application, and API packages
  ([ADR 0005](0005-layered-architecture.md)). The provision state machine is a
  table in the domain package that copies Ironic's.
- SandStack is the hardware. `fake-hardware` is the only driver, with Ironic's
  `fake` interfaces except for `noop` networking and `no-vendor`. Addresses and
  image locations in `driver_info` and `instance_info` are stored and never
  contacted.
- Work on a node finishes before the next request. A `/_sandstack` control holds
  work instead, which keeps the node in its transitional state with the lock of
  the only conductor. Further controls complete the work, fail it, or move it to
  the state in which Ironic waits for a ramdisk or an operator.
- One handler takes every path below the mount, because Pecan dispatches by
  controller object and reports unknown paths, methods, and missing arguments in
  its own forms.

## Consequences

- Existing sandboxes keep their catalog and paths until the variable is set.
- Clients can test provisioning, polling, locking, refusals, and failures, but
  not a management controller, an image, or what an inspection would find.
- Nodes of the sandbox do not host Compute servers.
- An allocation needs a node whose power state is known, so a test sets the
  power state of a new node first, where a real conductor would read it.
