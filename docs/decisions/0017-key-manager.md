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
- Read generated symmetric keys from an injected random source, so that tests
  can repeat them ([ADR 0006](0006-runtime-determinism.md)).
- Generate key pairs with the standard library and hand it the same source. Go
  does not promise to use that source for every algorithm, so key pairs are not
  repeatable and tests check their properties instead of their bytes. ML-DSA
  stays out until the supported Go version has it.
- Generate 4096-bit RSA key pairs and DSA key pairs from 2048 bits after the
  response. A reset, a deletion or a failure of the order cancels the
  generation. Every other order finishes before its response.
- Generate the key pairs of a project one at a time, apart for the two groups
  above. One project can then neither occupy every processor nor delay the
  orders of another.
- Keep quotas per project and check them before a creation.
- Serve transport keys and the errors of the secret store requests as Barbican
  does with its single default store. Do not model several secret stores.
- Leave out certificate authorities, which Barbican has removed.
- Keep the encryption key IDs of Image and Block Storage opaque. They do not
  refer to Key Manager secrets.

## Consequences

- Clients can test secret handling, sharing between projects and order polling
  without an HSM or database.
- Tests that depend on the protection of a secret need a real Barbican.
- An order normally finishes before its creation response is sent. A
  `/_sandstack` control holds orders so that a client's polling can be tested.
- A 4096-bit RSA key pair or a DSA one from 2048 bits takes seconds to generate.
  Its order stays `PENDING` in the meantime, longer when other such orders of its
  project wait before it.
