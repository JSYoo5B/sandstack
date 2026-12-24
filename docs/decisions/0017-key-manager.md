# ADR 0017: Key Manager as an Optional Test Double

## Status

Proposed.

## Context

Clients of an OpenStack cloud store certificates, passphrases and keys in Key
Manager (Barbican). Testing them needs its API: secrets stored in one or two
steps, containers, access control lists, consumers and key orders. Barbican's
purpose is to protect that data. SandStack keeps all state in the memory of one
process and has no means to protect any of it.

[ADR 0008](0008-implementation-scope.md) limits the served APIs. This record
adds one service to them.

## Decision

- Serve Key Manager v1 under `/key-manager/v1` on the single port
  ([ADR 0004](0004-service-url-layout.md)), with its own domain, application
  and API packages ([ADR 0005](0005-layered-architecture.md)).
- Keep the service off unless `SANDSTACK_KEY_MANAGER` is true. While it is off
  the catalog does not list it and its paths return `404`.
- Treat it as a test double that gives no protection. Payloads stay unencrypted
  in memory, and a reset removes them. They never appear in logs or error
  messages: the payload type prints a placeholder, and schema errors do not
  quote a payload value as Barbican's would.
- Follow Barbican's default configuration at commit
  `a65b3799cde32cba7aadba1b3dc16861518636e6`, including the policy defaults
  that apply with `enforce_scope` and `enforce_new_defaults`.
- Read generated keys from an injected random source, so that tests can repeat
  them ([ADR 0006](0006-runtime-determinism.md)).
- Generate symmetric keys only. Go's key pair generation does not take its
  randomness from an injected source, so an asymmetric order ends in `ERROR`.
- Leave out certificate authorities, transport keys, secret store
  administration and quotas.
- Keep the encryption key IDs of Image and Block Storage opaque. They do not
  refer to Key Manager secrets.

## Consequences

- Clients can test secret handling, sharing between projects and order polling
  without an HSM or database.
- Tests that depend on the protection of a secret need a real Barbican.
- An order normally finishes before its creation response is sent. A
  `/_sandstack` control holds orders so that a client's polling can be tested.
- Adding asymmetric orders needs a decision on repeatable key pairs.
