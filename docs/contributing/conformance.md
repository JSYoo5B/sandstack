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
| `SANDSTACK_CONFORMANCE_<SIDE>_ADMIN_CLOUD` | `clouds.yaml` entry for a project-scoped cloud administrator |
| `SANDSTACK_CONFORMANCE_<SIDE>_ADMIN_SYSTEM_CLOUD` | `clouds.yaml` entry for a system-scoped cloud administrator. Defaults to `ADMIN_CLOUD` with system scope |
| `SANDSTACK_CONFORMANCE_<SIDE>_ADMIN_TOKEN` | Marks a running SandStack and gives its control token |
| `SANDSTACK_CONFORMANCE_<SIDE>_SCRUB` | Comma-separated literal strings, such as host names, replaced in transcripts |

`<SIDE>` is `SUBJECT` or `REFERENCE`. The region and interface come from
the `clouds.yaml` entry or the standard `OS_REGION_NAME` and `OS_INTERFACE`
variables.

## Targets and identities

A target is either SandStack or another OpenStack cloud:

- In-process SandStack starts a server with generated credentials and
  administrator token for the whole run, with the optional Load Balancer, DNS,
  Key Manager, Placement, and Bare Metal services enabled.
- A running SandStack uses `<SIDE>_CLOUD` and `<SIDE>_ADMIN_TOKEN`. The
  control endpoint is the origin of the `clouds.yaml` auth URL.
- Another cloud needs `<SIDE>_CLOUD` and `<SIDE>_ALT_CLOUD`.

Scenarios that cross a project boundary call `env.Alt()`. A SandStack target
without `ALT_CLOUD` takes an administrator token from the SandStack control,
creates a project, a user with a generated password, and a `member` grant
through the Keystone API, as in
[Additional identities](../guides/identity.md#additional-identities), and
deletes the user and project after the scenario. Another cloud
uses the identity named by `ALT_CLOUD`, such as DevStack's `alt_demo`.

Scenarios that call Keystone administrator APIs use `env.Admin()` for a
project-scoped administrator or `env.AdminSystem()` for a system-scoped one,
which many Keystone rules require under `enforce_scope`. Both identities must
hold `admin`. A target with `ADMIN_CLOUD` or `ADMIN_SYSTEM_CLOUD` authenticates
that entry. When only `ADMIN_CLOUD` is set, `env.AdminSystem()` authenticates
it with `system_scope: all`. Otherwise a SandStack target takes a token from
[Administrator tokens](../guides/identity.md#administrator-tokens), and
another cloud skips the scenario on both sides with a message that names the
missing variable. For DevStack, describe the `admin` user in the `admin`
project as `ADMIN_CLOUD`.

Scenarios that check role-based policy call `env.Reader()`. Through
`env.Admin()`, it creates a project and a user named with the run ID in the
`default` domain, with a generated password, grants the user only the
`reader` role on that project, and authenticates it with project scope. The
user and project are deleted after the scenario. It works the same on
SandStack and on another cloud, and skips the scenario when the target has
no project-scoped administrator.

Administrator scenarios isolate their resources. `env.AdminDomain(suffix)`
creates a domain named with the run ID through `env.AdminSystem()`, and
disables and deletes it after the scenario, as Keystone requires. It needs
`POST /v3/domains` on both targets. `env.AdminProject(suffix)` creates a
project named with the run ID in the `default` domain through
`env.Admin()` and deletes it after the scenario.

The Compute, Block Storage, Networking, and Image administrator scenarios
are safe to run against a shared cloud. They act only on resources they
create and name with the run ID: flavors, key pairs, volume types, group types,
volume groups, volumes, networks, floating IPs, QoS policies, metadata
namespaces, images, and servers. Hosts, services, agents, and storage pools are
read without being recorded or changed. Quota changes target only a
project from `env.AdminProject`, never an existing project. Lists that an
administrator sees across projects are filtered by the scenario's own names
or IDs. A floating IP created with `floating_ip_address` takes the highest
address of the external IPv4 subnet's allocation pools that no port or
floating IP uses when the scenario starts, and the transcripts record it as
`{floating-address}`. Each resource is removed after the scenario.

SandStack holds asynchronous operations until a control completes them, as
described in the [volume guide](../guides/volume.md#create-and-provision-a-volume).
Scenarios call `env.Complete` after such a request. On a SandStack target this
calls the matching control. On another cloud it does nothing, and the
following Gophercloud waiter observes the transition.

Some scenarios depend on optional services of a reference cloud:

- `network-trunks`, `network-port-forwarding`, and `network-admin-qos` skip on
  both sides when a cloud without the SandStack controls does not load the
  `trunk`, `floating-ip-port-forwarding`, or `qos` extension.
- `load-balancer-lifecycle`, `dns-lifecycle`, `key-manager-secrets`,
  `placement-providers`, and `bare-metal-nodes` skip on both sides when the
  catalog of a cloud that is not in-process SandStack lacks the service. The
  Placement and Bare Metal scenarios need an administrator and act only on
  providers, traits, classes, nodes, and ports that they create. The Bare
  Metal scenario also needs the `fake-hardware` driver.
- `volume-backups` needs a running `cinder-backup` service, and
  `compute-remote-console` needs the noVNC proxy enabled in Nova. Without them
  the scenario fails.
- `volume-upload-image` reports the size and hash of the uploaded image as
  differences from a cloud that stores volume data; see
  [the Glance image](../guides/volume-upload-image.md#the-glance-image).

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

Transcripts record the identity that sent each request (`primary`, `alt`,
`reader`, `admin`, or `admin-system`), the method, the path, the query, the
`Content-Type` and microversion request headers, the JSON request body, the status, and
the `Content-Type`, `Location`, microversion, `Vary`, request ID, and
`X-Subject-Token` response headers. Other bodies are reduced to their
media type and length, and `text/*` bodies are kept as text.

Normalization keeps keys and JSON types and replaces values that differ by
deployment:

- UUIDs and hexadecimal IDs of 32 or more digits become `{uuid#N}` or
  `{hex32#N}`, numbered by first appearance within the transcript. The
  primary, second, and reader identities' user and project IDs become
  `{primary-user}`, `{primary-project}`, `{alt-user}`, `{alt-project}`,
  `{reader-user}`, and `{reader-project}`. Their user and project names
  become `{primary-name}`, `{alt-name}`, and `{reader-name}`.
  Administrator user and project IDs become `{admin-user}` and
  `{admin-project}`. Administrator names stay literal, because the bootstrap
  `admin` user, project, and role share one name.
- URLs are rewritten relative to each target's own catalog, as described in
  [Endpoint layout](#endpoint-layout). Request IDs become `req-{uuid}` and
  timestamps keep only their shape, such as `{time:0000-00-00T00:00:00Z}`.
  Fractional seconds of any precision become `.f`, so a fraction that is
  present on only one side remains a difference.
- MAC and IP addresses become `{mac}`, `{ipv4}`, or `{ipv6}`. CIDRs are kept.
- Passwords, secrets, `adminPass`, issued tokens, audit IDs, and host
  fields become placeholders. Request `X-Auth-Token` headers are never
  recorded. The auth URL host name and `SCRUB` strings are replaced
  everywhere.
- Resource names contain a per-run ID that becomes `{run}`. Values that a
  scenario discovers, such as the flavor, are registered with `env.Alias`.
- The first `Volume()` client of a scenario asks the target for
  `GET /types/default` without recording it. The default volume type's name
  and ID become `{default-volume-type}` and `{default-volume-type-id}`,
  because the name is deployment configuration, such as DevStack's
  `lvmdriver-1`. Other volume types keep their names.
- A numeric `serial` becomes `0`, because Designate derives a zone's serial
  from the clock. An uppercased run ID, as in custom resource class names,
  becomes `{RUN}`.
- The `catalog`, `endpoints`, `projects`, and `roles` arrays are compared
  as sets keyed by type, interface, or name, so an entry present on one side
  is reported as `catalog[type=placement]` or `roles[name=reader]`.
- `security_group_rules` arrays are sorted by direction, ethertype, protocol,
  ports, prefix, and description, because Neutron returns the rules of a group
  in no defined order. Rule IDs that first appear there become `{uuid}`.

### Endpoint layout

Deployments mount the same API at different URLs. DevStack serves Compute at
`/compute/v2.1` and Networking at `/networking`, while SandStack serves
Compute at `/compute/v2.1` and Networking at `/network`. Other deployments
register Compute with the project ID. The harness reads the public endpoints of each identity's token catalog in the
configured region and derives three bases for every endpoint whose path
contains a version segment such as `v2.1` or `v3`:

| Base | Example on DevStack | Example on SandStack | Placeholder |
| --- | --- | --- | --- |
| Endpoint | `{origin}/compute/v2.1` | `{origin}/compute/v2.1` | `{compute}` |
| Bookmark: endpoint without its version segment | `{origin}/compute` | `{origin}/compute` | `{compute-bookmark}` |
| Root: path before the version segment | `{origin}/compute` | `{origin}/compute` | `{compute-root}` |

A URL under an endpoint becomes `{service}/path`, which also covers request
paths and catalog URLs. Otherwise a URL under a root whose next segment is a
version, such as a version document link, becomes `{service-root}/path`. A
URL under a bookmark base becomes `{service-bookmark}/path`. Any other URL
becomes `{origin}/path`. A link therefore matches only when each target
builds it from its own endpoint the same way. A bookmark that omits the
project ID on a target whose endpoint contains it stays `{origin}/...` and is
reported. Block Storage catalog types map to `{volume}`. The Identity entry
is skipped because the auth URL already defines `{identity}`.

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

Prefer normalization when a value follows from the target's own
configuration that the harness can read, such as catalog endpoints or the
default volume type. Use an entry when the difference is content that only
one deployment has. The current entries cover DevStack's `placement` and
`compute_legacy` catalog services, its `anotherrole` role, and its
`invisible_to_admin` project. These match only `missing-field` differences,
so a catalog entry, role, or project that SandStack adds or changes is still
reported. The entries for the optional services match only `extra-field`,
for a reference that does not deploy them. A missing standard role, such as `reader`, is emulated behavior
and has no entry.

## Record a reference run

Do not commit transcripts or reports from a deployment to shared fixtures.
They stay in the report directory of the person who ran them. Record each
reference run, as the
[verification policy](../decisions/0009-verification-policy.md) requires, in
the pull request description, or in the commit message when the change has
no pull request:

```text
Reference run: <date>, harness at <commit>
Reference: DevStack <sha>, Keystone <sha>, Nova <sha>, ... (OpenStack <release>)
Configuration: VIRT_DRIVER=fake, ML2/OVN, Cinder LVM, endpoints under path prefixes
Scenarios: <names>
Result: <scenario>: <N> differences (<M> allowed), ...
Remaining: <difference> - <fixed in this change | deployment noise: reason | tracked in #issue>
```

Copy differences from `report.txt`, not from transcripts, and remove host
names, addresses, and account-specific paths. When a guide describes
behavior confirmed by a reference run, name the release and the relevant
configuration in that guide, and leave run details in the pull request.

## Add a scenario

Write one function per scenario in the matching
`test/conformance/<service>_scenarios_test.go` file and add it to the
`scenarios` table in `conformance_test.go`. Each function receives an `Env`:

- `env.Primary()` and `env.Alt()` return identities with service clients.
- `env.Reader()` returns an identity that holds only `reader` in a project
  that the scenario owns.
- `env.Admin()` and `env.AdminSystem()` return administrator identities, and
  `env.AdminDomain` and `env.AdminProject` create a domain or project that
  the scenario owns.
- `env.Name` builds a resource name with the run ID.
- `env.Cleanup` registers deletion right after a create. Cleanup runs after
  recording stops, ignores `404`, and runs when the scenario fails.
- `env.Poll` and `env.PollUntilGone` wrap Gophercloud waiters.
- `env.Complete` finishes an operation that SandStack holds.
- `env.RequireService` skips the scenario when a cloud's catalog lacks a
  service.
- `env.RequireNetworkExtension` skips the scenario when a cloud without the
  SandStack controls does not load a Neutron extension.
- `env.Quietly` runs setup without recording it.

Filter lists by the scenario's own names or IDs, because a real cloud
contains resources the scenario did not create. Use `require` for steps the
scenario depends on and `assert` for observed outcomes, so a reference
deviation still produces a complete transcript.
