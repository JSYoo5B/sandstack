# Conformance against a reference cloud

The conformance harness in `test/conformance` runs the same Gophercloud
v2.15.0 client scenarios against two targets, records normalized
request and response transcripts, and reports the differences. The
*subject* is normally SandStack. The *reference* is a real OpenStack
deployment, such as DevStack. A reference run is the observation
described in the [verification policy](../decisions/0009-verification-policy.md).

The harness is skipped by `go test ./...`. It runs only when
`SANDSTACK_CONFORMANCE=1` is set, so CI stays hermetic. The unit tests for
recording, normalization, diffing, and the allow-list always run.

## Run it

Compare two in-process SandStack servers. This run must report no
differences and checks the harness itself:

```sh
SANDSTACK_CONFORMANCE=1 \
SANDSTACK_CONFORMANCE_REPORT_DIR="$PWD/conformance-report" \
go test ./test/conformance -run TestConformance -count=1 -v
```

Compare in-process SandStack with a reference cloud. Describe each identity in
a standard `clouds.yaml`, found through `OS_CLIENT_CONFIG_FILE` or the usual
search locations. Both identities must be project members without the
`admin` role, and the second identity must belong to another project. A
scenario fails when it authenticates an identity that holds `admin`,
because administrators see other projects' resources:

```sh
OS_CLIENT_CONFIG_FILE=/path/to/clouds.yaml \
SANDSTACK_CONFORMANCE=1 \
SANDSTACK_CONFORMANCE_REFERENCE_CLOUD=devstack-demo \
SANDSTACK_CONFORMANCE_REFERENCE_ALT_CLOUD=devstack-alt-demo \
SANDSTACK_CONFORMANCE_REPORT_DIR=/tmp/conformance-report \
go test ./test/conformance -run TestConformance -count=1 -v -timeout 30m
```

When the reference cloud is reachable only through a proxy, set the standard
`HTTP_PROXY` or `HTTPS_PROXY` variables. Go bypasses the proxy for loopback
addresses, so the in-process subject is unaffected.

| Variable | Meaning |
| --- | --- |
| `SANDSTACK_CONFORMANCE` | Any nonempty value enables the harness |
| `SANDSTACK_CONFORMANCE_REPORT_DIR` | Directory for transcripts and reports. A temporary directory is created and logged when unset |
| `SANDSTACK_CONFORMANCE_ALLOWLIST` | Allow-list file. Defaults to `test/conformance/allowlist.json` |
| `SANDSTACK_CONFORMANCE_SCENARIOS` | Comma-separated scenario names to run. All run when unset |
| `SANDSTACK_CONFORMANCE_<SIDE>_CLOUD` | `clouds.yaml` entry for the primary identity. Unset starts SandStack in-process |
| `SANDSTACK_CONFORMANCE_<SIDE>_ALT_CLOUD` | `clouds.yaml` entry for the second identity |
| `SANDSTACK_CONFORMANCE_<SIDE>_ADMIN_TOKEN` | Marks a running SandStack and gives its control token |
| `SANDSTACK_CONFORMANCE_<SIDE>_SCRUB` | Comma-separated literal strings, such as host names, replaced in transcripts |

`<SIDE>` is `SUBJECT` or `REFERENCE`. The region and interface come from
the `clouds.yaml` entry or the standard `OS_REGION_NAME` and `OS_INTERFACE`
variables.

## Targets and identities

A target is either SandStack or another OpenStack cloud:

- In-process SandStack starts a server with generated credentials and
  administrator token for the whole run.
- A running SandStack uses `<SIDE>_CLOUD` and `<SIDE>_ADMIN_TOKEN`. The
  control endpoint is the origin of the `clouds.yaml` auth URL.
- Another cloud needs `<SIDE>_CLOUD` and `<SIDE>_ALT_CLOUD`.

Scenarios that cross a project boundary call `env.Alt()`. A SandStack target
without `ALT_CLOUD` creates a [runtime fixture](../guides/identity.md#manage-fixtures-at-runtime)
with a generated password and removes it after the scenario. Another cloud
uses the identity named by `ALT_CLOUD`, such as DevStack's `alt_demo`.

SandStack holds asynchronous operations until a control completes them, as
described in the [volume guide](../guides/volume.md#create-and-provision-a-volume).
Scenarios call `env.Complete` after such a request. On a SandStack target this
calls the matching control. On another cloud it does nothing, and the
following Gophercloud waiter observes the transition.

## Read the report

Each scenario writes `<report dir>/<scenario>/subject.json`,
`reference.json`, and `report.txt`. The report groups differences by
exchange, identified by method, service, path relative to the catalog
endpoint, and query:

```text
GET network /v2.0/ports/{uuid#3} (subject #7, reference #7)
  response.body.port.binding:vnic_type [missing-field]: reference "normal"
  response.body.port.status [value]: subject "ACTIVE", reference "DOWN"
```

| Kind | Meaning |
| --- | --- |
| `missing-exchange`, `extra-exchange` | Only the reference or only the subject sent the request |
| `status` | Different HTTP status |
| `header` | A recorded header differs or is absent on one side |
| `missing-field`, `extra-field` | Only the reference or only the subject has the field or array element |
| `type` | Different JSON types, for example a number and a string |
| `value` | Same type, different value |
| `message` | A `message`, `faultstring`, or `detail` text differs |

Transcripts record the method, the path, the query, the `Content-Type`
and microversion request headers, the JSON request body, the status, and
the `Content-Type`, `Location`, microversion, `Vary`, request ID, and
`X-Subject-Token` response headers. Other bodies are reduced to their
media type and length, and `text/*` bodies are kept as text.

Normalization keeps keys and JSON types and replaces values that differ by
deployment:

- UUIDs and hexadecimal IDs of 32 or more digits become `{uuid#N}` or
  `{hex32#N}`, numbered by first appearance within the transcript. The
  primary and second identities' user and project IDs become
  `{primary-user}`, `{primary-project}`, `{alt-user}`, and `{alt-project}`.
  Their user and project names become `{primary-name}` and `{alt-name}`.
- URLs under a catalog endpoint become `{service}/path`. Other URLs become
  `{origin}/path`. Request IDs become `req-{uuid}` and timestamps keep only
  their shape, such as `{time:0000-00-00T00:00:00Z}`. Fractional seconds
  of any precision become `.f`, so a fraction that is present on only one
  side remains a difference.
- MAC and IP addresses become `{mac}`, `{ipv4}`, or `{ipv6}`. CIDRs are kept.
- Passwords, secrets, `adminPass`, issued tokens, audit IDs, and host
  fields become placeholders. Request `X-Auth-Token` headers are never
  recorded. The auth URL host name and `SCRUB` strings are replaced
  everywhere.
- Resource names contain a per-run ID that becomes `{run}`. Values that a
  scenario discovers, such as the flavor, are registered with `env.Alias`.
- The `catalog`, `endpoints`, and `roles` arrays are sorted by type,
  interface, or name before comparison.

Requests inside `env.Poll` form a polling group. Consecutive identical
requests in a group collapse into the last one and are marked `polled`, so
a cloud that needs ten polls and a sandbox that needs one compare equally.

Check transcripts before you attach or commit them. Normalization does not
know every deployment-specific value. Add a `SCRUB` value for anything that
remains, such as a compute host name that appears in a message.

## Allow-list policy

The test fails when a difference has no allow-list entry. Entries live in
`test/conformance/allowlist.json`:

```json
[
  {
    "scenario": "network-lifecycle",
    "exchange": "GET network /v2.0/ports/*",
    "field": "response.body.port.status",
    "kind": "value",
    "reason": "OVN reports DOWN for an unbound port; SandStack has no port binding"
  }
]
```

`scenario`, `exchange`, and `field` match with `*` wildcards. An empty
`field` matches every field, and an empty `kind` matches every kind. Every
entry needs a `reason`.

Add an entry only for a difference that SandStack does not intend to
emulate, such as deployment configuration, backend drivers, or extensions
outside the [implementation scope](../decisions/0008-implementation-scope.md).
Fix SandStack, or record the gap in its issue, when the difference is in
emulated behavior. Keep entries narrow. Do not allow a whole exchange when
only a field differs.

Do not commit transcripts or reports from a deployment to shared fixtures.
Record the reference release, relevant configuration, and sanitized
observations in the issue or pull request, as the
[verification policy](../decisions/0009-verification-policy.md) requires.

## Add a scenario

Write one function per scenario in the matching
`test/conformance/<service>_scenarios_test.go` file and add it to the
`scenarios` table in `conformance_test.go`. Each function receives an `Env`:

- `env.Primary()` and `env.Alt()` return identities with service clients.
- `env.Name` builds a resource name with the run ID.
- `env.Cleanup` registers deletion right after a create. Cleanup runs after
  recording stops, ignores `404`, and runs when the scenario fails.
- `env.Poll` and `env.PollUntilGone` wrap Gophercloud waiters.
- `env.Complete` finishes an operation that SandStack holds.
- `env.Quietly` runs setup without recording it.

Filter lists by the scenario's own names or IDs, because a real cloud
contains resources the scenario did not create. Use `require` for steps the
scenario depends on and `assert` for observed outcomes, so a reference
deviation still produces a complete transcript.
