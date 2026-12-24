# Quotas in the Networking sandbox

[Networking sandbox](network.md)

Use the project token from the [Identity fixture](identity.md) to read
the Neutron quota limits of the token's project and the resources it
uses. An `admin` token also [administers quotas](#administer-quotas). Source revisions for the operations and tracking rules are linked
below.

SandStack enforces network, subnet, port, router, floating IP, security
group, security group rule, RBAC policy, subnet pool, and trunk limits for
supported resource creation in the authenticated project. Use these SandStack controls to make exhaustion
and recovery repeatable:

| Resource | Control suffix and scenario |
|---|---|
| Network | [`network-quota`](#exercise-network-quota-exhaustion) |
| Subnet | [`subnet-quota`](#exercise-subnet-quota-exhaustion) |
| Port | [`port-quota`](#exercise-port-quota-exhaustion) |
| Router | [`router-quota`](#exercise-router-quota-exhaustion) |
| Floating IP | [`floatingip-quota`](#exercise-floating-ip-quota-exhaustion) |
| Security group | [`security-group-quota`](#exercise-security-group-quota-exhaustion) |
| Security group rule | [`security-group-rule-quota`](#exercise-security-group-rule-quota-exhaustion) |
| RBAC policy | [`rbac-policy-quota`](#exercise-rbac-policy-quota-exhaustion) |

Each control starts with `/_sandstack/network/projects/{project_id}/`.

## Read the project's limits

Use `quotas.Get` in Gophercloud v2.15.0 with the token's project ID. It
sends `GET /v2.0/quotas/{project_id}` under the `network` endpoint, which
returns `200` with a flat `quota` object. See the [Neutron quota
controller] and [Gophercloud quotas].

| Key | Limit |
|---|---|
| `network` | 100 |
| `subnet` | 100 |
| `subnetpool` | -1 |
| `port` | 500 |
| `router` | 10 |
| `router_route` | 30 |
| `floatingip` | 50 |
| `security_group` | 10 |
| `security_group_rule` | 100 |
| `rbac_policy` | 10 |
| `trunk` | -1 |

The key set is the resources registered by ML2, the L3 router plugin,
and the `extraroute`, `security-group`, `rbac-policies`, and `trunk` extensions. The values are
the defaults of Neutron's `[QUOTAS]` options. `subnetpool` and `trunk` have no
option of their own, so they fall back to `default_quota`, which is `-1`
(unlimited). See [Neutron quota defaults], [Neutron quota default
lookup], [Neutron ML2 tracked resources], [Neutron L3 tracked
resources], [Neutron extra route quota registration], [Neutron security
group quota registration], [Neutron RBAC quota registration], and [Neutron
trunk quota registration].

`router_route` limits the static routes of each router, not the project's
total. A router update or `add_extraroutes` call that would leave a router
with more routes than the limit returns `409` with `Quota exceeded for
resources: ['router_route'].` and keeps the previous routes. See [Neutron
extra route quota check].

`GET /v2.0/quotas/{project_id}/default` always returns these defaults.
Current limits and detailed usage reflect the project's quota overrides. See the [Neutron quota controller].

Current limits, defaults, and detailed usage decode the project ID in
the URL once before comparing it with the token's project. Equivalent
encoded IDs read the same project. Double-encoded IDs retain their
literal percent sequence and follow the other-project `403` rules below.
Both `/details` and `/details.json` support equivalent encoded project
IDs. See [URI equivalence] and [URI decoding].

## Look up the token's project

`GET /v2.0/quotas/tenant` returns
`{"tenant":{"tenant_id":"..."}}` and `GET /v2.0/quotas/project` returns
`{"project":{"project_id":"..."}}` for the token's project, with or
without a `.json` suffix. An unscoped token receives `400` with
`QuotaMissingTenant`. Gophercloud v2.15.0 has no call for these paths.
The `quotas` [extension](network-extensions.md) is listed. See the
[Neutron quota extension controller].

## Read current usage

Use `quotas.GetDetail` with the token's project ID. Gophercloud sends
`GET /v2.0/quotas/{project_id}/details.json`. SandStack also accepts the
path without `.json`. The response maps each key above to
`{"limit":...,"used":...,"reserved":0}`. See the [Neutron quota details
controller].

Neutron's default quota driver counts the database rows whose
`project_id` is the project. SandStack counts its state the same way:

- `network`, `subnet`, `port`, `router`, and `floatingip` count the
  resources owned by the project.
- `security_group` includes the project's default security group, and
  `security_group_rule` includes its four rules, once the group exists.
  Reading quotas does not create the default group. See [Discover the
  default security group](network-security.md#discover-the-default-security-group).
- The external network and its subnet belong to the administrative
  project and do not count for other projects.
- Router gateway ports and floating IP ports have no project, so they do
  not count as `port` usage. Neutron creates them with an empty project
  ID. See [Neutron gateway port] and [Neutron floating IP port].
- `rbac_policy` counts the [network](network-rbac.md) and
  [security-group](network-security-group-rbac.md) policies the project
  created. Sharing a group does not copy it or change SG/rule quota ownership. A port that another project creates on a shared
  network counts toward that other project's `port` usage.
- `subnetpool` counts the [subnet pools](network-subnet-pools.md) the
  project owns. A pool's own `default_quota` limits the addresses its
  subnets allocate and is separate from this key.
- `trunk` counts the [trunks](network-trunks.md#quota) the project owns.
- `router_route` usage is always `0`, because the limit applies per
  router. See [Neutron extra route usage].
- `reserved` is always `0`, because SandStack makes no reservations.

See [Neutron detailed quotas], [Neutron no-lock usage], and [Neutron
row count].

## Exercise network quota exhaustion

The named scenario uses Gophercloud v2.15.0 to create a private network,
observe the project's usage, hit a network limit, and retry after deleting
a network or clearing the limit. A network create that would exceed the
current limit returns `409` with this response:

```json
{"NeutronError":{"type":"OverQuota","message":"Quota exceeded for resources: ['network'].","detail":""}}
```

The check counts owned networks, including the primary fixture network.
A shared network owned by another project and the administrative external
network do not consume the caller's quota. A rejected creation leaves
network usage unchanged and creates no default security group or network
ID. Deletion frees capacity. Existing networks remain when a limit is
lowered below usage. These rules follow the [quota enforcement hook],
[quota reservation check], and [OverQuota exception].

Set a deterministic limit through SandStack's own administrator control:

```sh
curl --fail -X PUT \
  -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  -H 'Content-Type: application/json' \
  -d '{"limit":1}' \
  "http://127.0.0.1:8080/_sandstack/network/projects/${PROJECT_ID}/network-quota"
```

The body must contain exactly one `limit` field with an integer from `-1`
to `2147483647`. Zero prevents further creation; `-1` means unlimited.
Fractions, null, duplicate or unknown fields, extra JSON values, and
bodies over 4 KiB return `400` without changing the limit. The known
project ID is decoded once. Unknown or double-encoded IDs return `404`.
Missing, incorrect, or repeated administrator token headers return `401`
before reading the body or changing state. Both successful methods return
`204` with an empty body.

Send `DELETE` to the same control URL to restore the default network
limit of 100. The [sandbox reset](reset.md) also clears all overrides.
Neither action changes defaults or other projects' limits. Reading
`quotas.Get` and `quotas.GetDetail` shows the current network limit;
`GET /v2.0/quotas/{project_id}/default` still reports 100.

The control and the [native quota update](#administer-quotas) store the
same per-project limits, and enforcement reads them. Enforcement beyond
the resources listed above and reservations are outside this scenario.
The atomic check and insertion
are a SandStack consistency guarantee; they do not reproduce every race
of Neutron's no-lock database driver. Error ordering is covered for
supported own-project, nonshared requests, including quota rejection
before availability-zone existence checks.

## Exercise subnet quota exhaustion

The IPv4 subnet scenario uses Gophercloud v2.15.0 to create a subnet on
an owned private network, observe exhaustion, delete the subnet, and
retry. `subnets.Create` returns `409` when the next owned subnet would
exceed the current limit:

```json
{"NeutronError":{"type":"OverQuota","message":"Quota exceeded for resources: ['subnet'].","detail":""}}
```

Use `PUT /_sandstack/network/projects/{project_id}/subnet-quota` with
`{"limit":N}` to set the limit. It has the same administrator header,
strict body, range, encoded project ID, and `204` behavior as the network
control above. `DELETE` restores the default subnet limit of 100; reset
clears all quota overrides. Resource limits are independent.
`quotas.Get` and `quotas.GetDetail` report the override, while `/default`
continues to report 100.

Only owned subnets count, including any fixture subnet owned by the
project. The external fixture subnet and visible foreign subnets do not
consume the caller's quota. A rejected request leaves the parent network's
subnet references and revision unchanged and allocates no subnet ID.
Deleting a subnet frees capacity. Failed creation, including overlap
rejection while below quota, consumes no capacity. Lowering the limit
does not remove existing subnets; `-1` disables the limit.

This scenario covers the sandbox's supported IPv4 payloads on owned
private networks, with DHCP disabled and no ports for the deletion flow.
IPv6, subnet pools, and shared-network subnet creation remain outside
its scope. Neutron serves subnets through its Pecan API, whose
[hook order] places quota enforcement before plugin work. For a valid UUID
and supported payload, quota rejection precedes parent-network lookup,
overlap checks, and IPAM work. Ordinary request syntax validation still
precedes quota checks.
See the [quota enforcement hook],
[subnet body preparation], [subnet attributes], and [subnet OverQuota exception].

## Exercise port quota exhaustion

The client-port scenario uses Gophercloud v2.15.0 with an owned private
network and a small IPv4 subnet with DHCP disabled. Create a port, reach
its project limit, delete the port, and retry creation to reuse the freed
address. `ports.Create` returns `409` when another port would exceed the
current limit:

```json
{"NeutronError":{"type":"OverQuota","message":"Quota exceeded for resources: ['port'].","detail":""}}
```

Use `PUT /_sandstack/network/projects/{project_id}/port-quota` with
`{"limit":N}`. The administrator header, strict body, supported range,
encoded project ID, and `204` result match the network control above.
`DELETE` restores the default port limit of 500; reset clears the override.
Current quotas and details expose the override, while `/default` remains
500. Zero prevents further public creation, `-1` means unlimited, and
lowering a limit preserves existing ports.

The public-create quota check precedes network lookup, default security
group lookup or creation, address selection, and port ID allocation.
Quota rejection leaves existing ports and network state unchanged. A
failed address allocation below quota consumes no port capacity. Request
syntax validation still runs before the quota hook. This follows the
Pecan [hook order], [quota enforcement hook], and [port attribute
validation]. The scenario covers single client-created ports with the
sandbox's supported IPv4 modes.

Usage counts project-owned ports, including ports created on another
project's shared network. A visible foreign network does not itself add
usage. Internal router-interface creation bypasses the public port-create
quota check, as in Neutron's [direct plugin port creation]. Its port has
the router's project ID, so it consumes capacity for subsequent public
port requests. Attaching an existing port or updating it creates no new
row and is not quota-checked. Router gateway and floating IP ports have
empty project IDs and do not consume the caller's quota. See the
[owned router interface port], [unowned gateway port], and [unowned
floating IP port].

## Exercise router quota exhaustion

The router scenario uses Gophercloud v2.15.0 to create a gateway-free
router in the authenticated project, hit a limit, delete the router, and
retry. Another creation that would exceed the limit returns `409`:

```json
{"NeutronError":{"type":"OverQuota","message":"Quota exceeded for resources: ['router'].","detail":""}}
```

Use `PUT /_sandstack/network/projects/{project_id}/router-quota` with
`{"limit":N}`. The administrator header, strict body, supported range,
encoded project ID, and empty `204` result match the network control
above. `DELETE` restores the default router limit of 10; reset clears
all overrides. Current quotas and details reflect this independent
project limit, while `/default` always reports 10. Zero blocks further
creation, `-1` means unlimited, and lowering a limit preserves existing
routers. Deletion frees capacity.

Only owned routers count. Quota rejection occurs before router IDs,
attributes, insertion, or gateway work, leaving existing routers and
ports unchanged. Quota enforcement also precedes availability-zone
existence and gateway-network lookup for otherwise valid requests.
Request syntax validation and the policy check remain earlier.
A failed gateway setup below quota creates no stored router and consumes
no capacity. See the [extension create order],
[router creation], and [router availability-zone validation].

The baseline scenario uses single, project-owned routers without an
external gateway or attached interfaces. Existing gateway and interface
operations retain their separately documented behavior.

## Exercise floating IP quota exhaustion

Use Gophercloud v2.15.0 to allocate an unassociated Floating IP on the
fixture external network. It starts `DOWN` with no associated port,
router, or fixed IP. At the project limit, another `floatingips.Create`
returns `409`:

```json
{"NeutronError":{"type":"OverQuota","message":"Quota exceeded for resources: ['floatingip'].","detail":""}}
```

Set the limit with `PUT` to
`/_sandstack/network/projects/{project_id}/floatingip-quota` and
`{"limit":N}`. The administrator header, strict body, range, encoded ID,
and `204` response match the network control above. `DELETE` restores
the default of 50; reset clears the override. Current quotas and details
report the override, while `/default` always reports 50. Zero blocks
further allocation, `-1` is unlimited, and lowering a limit preserves
existing Floating IPs.

Usage counts only the project's Floating IP rows. A quota failure occurs
before external-network lookup, address selection, association, IDs, or
backing-port creation. It preserves existing allocations and state. The
internal Floating IP port has an empty project ID and bypasses the public
port quota; it does not consume the caller's port quota. Deleting the
Floating IP frees its address and quota capacity, so the same client can
retry and reuse the address. See [Floating IP creation] and
[Floating IP deletion].

A distinct failure occurs when the external pool is exhausted while the
project is below quota. It returns `409 IpAddressGenerationFailure` with
`No more IP addresses available on network <network_id>.` Failed pool
allocation leaves usage and backing-port counts unchanged. Freeing an
address permits retry. See [IPAM pool exhaustion] and [IPAM exception].

This scenario covers single, project-owned, unassociated Floating IPs
on the fixture external network. It needs no NAT or dataplane runtime.
The [extension create order] places quota enforcement before plugin
network lookup and IPAM for supported valid payloads; syntax validation
and the policy check still run first. Association retains its separate
[Floating IP behavior](network-floating-ips.md).

## Exercise security group quota exhaustion

Use Gophercloud v2.15.0 to create a custom security group, reach its
project limit, delete that custom group, and retry. Public creation that
would exceed the group limit returns `409`:

```json
{"NeutronError":{"type":"OverQuota","message":"Quota exceeded for resources: ['security_group'].","detail":""}}
```

Set the limit with `PUT` to
`/_sandstack/network/projects/{project_id}/security-group-quota` and
`{"limit":N}`. The administrator header, strict body, range, encoded ID,
and `204` result match the network control. `DELETE` restores the default
of 10; reset clears the override. Current quotas and details reflect the
project limit, while `/default` remains 10. Zero blocks public creation,
`-1` is unlimited, and lowering the limit preserves existing groups.

Owned groups count toward usage, including the default group. The quota
check precedes implicit default-group initialization and ID allocation,
so a rejected public create changes no groups, rules, or identifiers.
Reserved `default` names retain `409 SecurityGroupDefaultAlreadyExists`
before quota enforcement. Deleting an explicit custom group frees
capacity; the default group's existing deletion refusal is unchanged.

Neutron's implicit initialization order has two observable exceptions:

- In a fresh project with zero groups and a limit of one, the first
  custom-group request passes its one-group quota check. The plugin then
  creates the default group and the custom group, leaving two groups and
  six stock rules. A subsequent public create is over quota.
- With a zero limit, public creation leaves the fresh project at zero
  groups. Listing security groups or security group rules can still
  initialize the default group and its four rules when the rule quota
  permits that allocation. Quota and individual
  detail reads do not initialize it. Network and port operations retain
  their existing implicit initialization paths.

These rules follow the [extension create order], [security group
creation], [security group list initialization], [implicit default group],
and [reserved group name validation]. Guards apply only to explicit
public group creation, never to the implicit initializer.

The scenario uses ordinary project-owned groups and stock default rules.
Generated rules follow the separate [rule quota scenario](#exercise-security-group-rule-quota-exhaustion)
and the [generated-rule quota check].

## Exercise RBAC policy quota exhaustion

Use Gophercloud v2.15.0 `rbacpolicies.Create` to share an owned private
network with a concrete project target using `access_as_shared`. At the
project's policy limit, another create returns `409`:

```json
{"NeutronError":{"type":"OverQuota","message":"Quota exceeded for resources: ['rbac_policy'].","detail":""}}
```

Set the limit with `PUT` to
`/_sandstack/network/projects/{project_id}/rbac-policy-quota` and
`{"limit":N}`. The administrator header, strict body, range, encoded ID,
and `204` result match the network control. `DELETE` restores the default
of 10; reset clears the override. Current quotas and details report this
independent limit, while `/default` remains 10. Zero blocks further
creation, `-1` is unlimited, and lowering a limit preserves existing
policies and sharing access.

Usage counts rows created by the project, independent of the target
project. A quota failure changes no policy, network revision, or target
visibility. For example, after sharing network A at a limit of one,
sharing B fails and B remains inaccessible to the target. Delete the
policy for A to revoke that access and free capacity; retrying B then
succeeds and makes B visible. The scenario uses no target ports, so the
existing in-use policy-deletion refusal does not prevent cleanup.

Updating a policy's target creates no new row and remains available
when the project is over its current limit, subject to normal update
checks. Network deletion removes its policies and frees capacity. See
[RBAC policy creation], [RBAC quota count], and [RBAC network cascade].

For supported valid payloads, the [extension create order] places quota
before network ownership callbacks, action validation, uniqueness
checks, IDs, and network revision changes. Existing object-type and
empty-target validation remain earlier. This scenario covers explicit
single policies on owned private networks with a concrete UUID target.
It omits bulk, wildcard, external-access, and administrator policy
precedence. Native automatic sharing or external policies bypass the
public quota hook; SandStack has no equivalent automatic insertion path
and adds none here. See [automatic shared-network policies] and
[automatic external-network policies].

## Exercise security group rule quota exhaustion

Use Gophercloud v2.15.0 to create a rule in an owned security group, reach
the project's rule limit, delete a rule, and retry. Single-rule creation
and supported one-group batches return `409` when the requested rule
count would exceed the current limit:

```json
{"NeutronError":{"type":"OverQuota","message":"Quota exceeded for resources: ['security_group_rule'].","detail":""}}
```

Set the limit with `PUT` to
`/_sandstack/network/projects/{project_id}/security-group-rule-quota` and
`{"limit":N}`. The administrator header, strict body, range, encoded ID,
and `204` result match the network control. `DELETE` restores the default
of 100; reset clears the override. Current quotas and details report the
override, while `/default` remains 100. Zero prevents new rules, `-1`
is unlimited, and lowering a limit preserves existing groups and rules.
Deleting an owned rule frees capacity.

Usage includes all rules in the project's groups: four stock default-group
rules, two stock rules for each newly created custom group, and explicit
client rules. A public batch checks its full requested count after
the policy check, which looks up the group, and before remote references, checking duplicates, or
allocating IDs. A rejected batch changes no rules or parent revision;
a retry with exactly enough capacity succeeds atomically. Request syntax
validation remains earlier. See the [extension create order] and [rule batch backend].

Generated rules also consume capacity. An absent default group needs
four rule slots before any of its IDs are allocated. A custom group
first ensures the default group, then needs two additional slots. Thus:

- A fresh project with a rule limit of three cannot initialize its default
  group. Group and rule lists, network creation, and port creation that
  require initialization return the same `409`, with no default group or
  generated rules left behind.
- At a limit of four, custom-group creation can initialize the default
  group and its four rules, then fail when the custom group's two rules
  would exceed the limit. The default group remains; no custom group is
  stored. Raising the limit to six permits retry.
- An existing default group needs no new rule slots. Lowering the limit
  below its current usage does not break group or rule reads or operations
  that merely reuse that group. New rule or custom-group requests still
  check their additional rule counts.

These rules follow [generated rule creation] and [implicit rule callbacks].
The source's [callback error conversion] preserves an underlying quota
failure as `409 OverQuota`. List operations propagate initialization
failure instead of returning a successful empty result. Quota and
individual detail reads do not initialize default groups.

This scenario uses stock generated-rule templates, ordinary project-owned
groups, single client rules, and batches with one group and one project.
It does not change the [default rule
templates](network-security.md#default-rule-templates). Invalid mixed-group batches retain the
sandbox's earlier request rejection; their error precedence relative to
quota is not advertised.

## Read another project's quotas

The primary fixture user holds `member` and `reader`. Neutron checks the
`get_quota` policy when the requested project is not the token's project,
and its default rule requires the admin role or the manager role. So for
that user `GET /v2.0/quotas/{other_project_id}` and its `/default` path
return `403`, while `admin` and `manager` tokens read them. Neutron's
[quota query](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/quota/driver.py#L56-L77)
covers only the token's project without the admin or service role, so a
`manager` token reads the default limits of another project, not its
overrides. See [Networking policy](network-policy.md).

```json
{"NeutronError":{"type":"PolicyNotAuthorized","message":"rule:get_quota is disallowed by policy","detail":""}}
```

The details path does not use the policy. It requires an admin context,
which an `admin` token has, and otherwise returns `403` with an
`AdminRequired` error, `User does not have admin privileges: Only admin is
authorized to access quotas for another project.` See the [Neutron quota policies], [Neutron quota details
controller], and [neutron-lib AdminRequired].

## Administer quotas

Neutron stores a quota row for each limit that a project overrides. The
SandStack controls above and these routes write the same limits, and
resource creation enforces them.

| Request | Gophercloud v2.15.0 call | Result |
|---|---|---|
| `GET /v2.0/quotas` | none | `200` with `quotas`: every project that has an overridden limit, ordered by project ID. Each entry holds all eleven limits, defaults included, plus `project_id` and `tenant_id`. |
| `PUT /v2.0/quotas/{project_id}` | `quotas.Update` | `200` with the project's `quota` limits after the change. |
| `DELETE /v2.0/quotas/{project_id}` | `quotas.Delete` | `204`. Every limit of the project returns to its default. |

`GET /v2.0/quotas` checks `get_quota` against the token's own project,
so `admin` and `manager` tokens pass. An `admin` token sees every entry,
and a `manager` token only its own project's. Other tokens
receive the `403` shown above. `PUT` and `DELETE` check `update_quota`
and `delete_quota`, which require `admin`. Other tokens receive `403`
with `rule:update_quota is disallowed by policy` or
`rule:delete_quota is disallowed by policy` before the body is read. The
project ID needs no Keystone project. See the [Neutron quota controller]
and [Neutron quota policies].

The update body is `{"quota":{...}}` with any of the eleven resource keys.
A missing body, or one without a `quota` object, returns `500`, as the [quota
controller fails to read it](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/quotasv2.py#L130-L132).
A body on any other quota request except `POST` also returns `500`, because
the controller methods take none. A body that is not JSON returns
`400 MalformedRequestBody` before the policy check.
Neutron's request body checks return `400` with `HTTPBadRequest`:

| Body | Message |
|---|---|
| Also contains `quotas` | `Bulk operation not supported` |
| Unknown key, including `project_id` and `tenant_id` | `Unrecognized attribute(s) '{keys}'` |

Each value is converted with Python's `int()`: integers, booleans,
integer strings, and numbers with a fraction, which are truncated. Any
other value returns `400` with `InvalidInput` and
`Invalid input for operation: '{value}' is not an integer.` A converted
value must be `-1` or between `0` and `2147483647`; otherwise the
response is `400` with `HTTPBadRequest`, for example
`Invalid input for network. Reason: '-2' is too small - must be at least '-1'.`
or `Invalid input for port. Reason: '2147483648' is too large - must be no larger than '2147483647'.`
See the [Neutron request body checks], [Neutron integer conversion], and
[Neutron range validation].

Unless `force` is `true`, a limit other than `-1` must not be below the
project's current usage, as counted for the details route. Otherwise the
response is `400` with `HTTPBadRequest` and
`Quota limit {limit} for {resource} must be greater than or equal to already used {used}`,
naming the first such key in body order, and no limit changes.
`check_limit` is accepted and ignored. A `DELETE` for a project without
overridden limits returns `404` with `ProjectQuotaNotFound` and
`Quota for project {project_id} could not be found.` See the [Neutron
quota driver] and [neutron-lib ProjectQuotaNotFound].

The quota reads and list ignore query parameters, including `fields`.

## Verification

Rule quota checks use Gophercloud and raw HTTP for single-rule recovery,
aggregate batch rejection and exact-fit retry, generated default/custom
rule ordering, and implicit failures through group/rule lists, network
creation, and port creation. The checks also cover existing-default reads
after lowering the limit, controls/defaults/reset, unchanged state, and
project ownership. Application tests cover default 100, IDs and revisions,
failed batches, and concurrency; query errors also propagate across the
compute orchestration interface without adding a Nova error-shape claim.
This unit follows Neutron `4d42ed43b40574400da4b931716a50e9752c5fe9`
and neutron-lib `5da6489a724035ee44107a2ef114e157c08bff62`. These are
source-backed SandStack checks without a reference deployment observation.

RBAC quota checks use Gophercloud to observe target network visibility
before sharing, quota rejection without access or revision changes,
revocation, deletion/retry, independent project usage, defaults, and
controls/reset. Application checks cover default 10, update while over
quota, network cascade recovery, invalid limits, and concurrency. The
source profile uses the same Neutron and neutron-lib
revisions as the subnet scenario below; no reference deployment
observation is claimed.

Security group checks use Gophercloud for initialized-project exhaustion,
exact error bodies, preserved groups and rules, deletion/retry, ownership
isolation, limits/defaults, and control validation/reset. Separate fresh
project flows check zero-limit list initialization and the one-limit
implicit-default exception without listing prematurely. Application
checks cover default 10, reserved-name precedence, ID preservation, and
concurrent creation. This uses the same Neutron and
neutron-lib revision pair as the subnet scenario below; no reference
OpenStack observation is claimed.

Floating IP checks use Gophercloud for unassociated allocation, exact
quota failures, preserved state, ownership isolation, deletion/address
reuse, and controls/defaults/reset. The pool-exhaustion regression narrows
the existing external subnet's allocation pool through an administrator
SDK request, then checks the exact native error, unchanged state, and
retry after deletion. Application checks cover default 50, backing-port
exclusion, rollback, and concurrency. The source profile uses the same
Neutron and neutron-lib revisions as the subnet scenario below; no
reference deployment observation is claimed.

Router exhaustion checks use Gophercloud for the last slot, exact `409`
responses, preserved resources and usage on failure, project isolation,
delete and retry, unlimited mode, defaults, and control removal/reset.
Raw HTTP checks cover quota precedence over unknown availability zones
and gateway UUIDs. Application checks cover default 10, concurrency,
invalid limits, and gateway-failure capacity rollback. The source profile
is the same Neutron and neutron-lib revision pair as the
subnet scenario below; no reference deployment observation is claimed.

Port quota checks use Gophercloud to observe address-allocation failure
below quota, exact `409` responses at the limit, unchanged live state,
address reuse after deletion, independent project usage, and control
removal/reset. A separate SDK flow checks internal router-interface
creation at a zero port limit and its effect on subsequent public port
capacity. Application checks cover the default 500, shared-network
ownership, unlimited mode, invalid limits, reset, and concurrency. This
scenario uses the same Neutron and neutron-lib revisions as subnet
exhaustion below; no reference deployment observation is claimed.

Subnet exhaustion checks use the same SDK boundary to observe overlap
failure below quota, the last slot, exact `409` responses, unchanged
parent references and revisions, another project's independent usage,
delete and retry, and control removal/reset. Application checks cover
owned counts, default exhaustion, failed-create capacity, and concurrent
creation. This scenario follows Neutron
`8acc61d783cadb98f377145ffc4ec2e7270b48fc` with neutron-lib
`5da6489a724035ee44107a2ef114e157c08bff62` and its Pecan API;
no reference deployment observation is claimed.

The network exhaustion checks use Gophercloud v2.15.0 against the assembled
SandStack handler to observe the last free slot, exact `409` response,
unchanged state after rejection, project isolation, deletion and retry,
unlimited limits, control removal, and reset. Raw HTTP checks cover the
administrator boundary, strict control bodies, encoded project IDs,
unchanged defaults, and quota rejection before unknown availability zones.
Application tests cover default exhaustion, shared foreign ownership,
no security-group or ID side effects, and concurrent creation. The source
profile for this scenario is Neutron
`8acc61d783cadb98f377145ffc4ec2e7270b48fc` and neutron-lib
`90bf6b00858d707d8b7f4c3064a11b13cc5fe4ff`. No reference deployment
observation is claimed.

Run `go test ./...`. Unit tests check the default limits, the usage
counts for project resources, gateway and floating IP ports, the
external network, another project, and that reading quotas does not
create the default security group. A Gophercloud test checks that
usage grows after creating a network, subnet, and port, that an
additional fixture project reads its own usage, and that the primary
project's requests for that project return `403`. A raw HTTP test checks
the exact bodies and refusals against the pinned Neutron source. No
reference deployment was observed.

Encoded-project path regressions use Gophercloud to read limits and
detailed usage, and the service client to read defaults. They compare
canonical and encoded results, verify network usage increases and
decreases with creation and deletion, and preserve limits. HTTP checks
cover all four read paths, authentication, scope, query validation,
other-project and double-encoded refusals, and prohibited writes. These
checks follow Neutron `0ad890364c4c5d718332c53acf79240f41d1b440` and
neutron-lib `e41f4032161fb41dcef9c751c015592ebe769734`, verified as the
latest upstream commits when added. They run against SandStack without a
reference OpenStack deployment.

[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Neutron quota controller]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py#L51-L171
[Neutron quota details controller]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/quotasv2_detail.py#L47-L62
[Neutron quota policies]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/quotas.py#L27-L83
[Neutron quota defaults]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/quota.py#L31-L111
[Neutron quota default lookup]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/quota/resource.py#L94-L102
[Neutron ML2 tracked resources]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/plugins/ml2/plugin.py#L294-L301
[Neutron L3 tracked resources]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/services/l3_router/l3_router_plugin.py#L129-L130
[Neutron extra route quota registration]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/extraroute.py#L22-L28
[Neutron extra route quota check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/extraroute_db.py#L126-L130
[Neutron extra route usage]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/extraroute_db.py#L44-L53
[Neutron security group quota registration]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/securitygroup.py#L320-L329
[Neutron RBAC quota registration]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/rbac.py#L142-L149
[Neutron trunk quota registration]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/trunk.py#L26-L36
[Neutron detailed quotas]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/quota/driver.py#L79-L118
[Neutron no-lock usage]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/quota/driver_nolock.py#L96-L98
[Neutron row count]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/quota/resource.py#L346-L361
[Neutron gateway port]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/l3_db.py#L377
[Neutron floating IP port]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/l3_db.py#L1549
[neutron-lib AdminRequired]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/exceptions/__init__.py#L85-L94
[Gophercloud quotas]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/quotas/requests.go#L9-L21

[quota enforcement hook]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
[quota reservation check]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver_nolock.py#L61-L98
[OverQuota exception]: https://github.com/openstack/neutron-lib/blob/90bf6b00858d707d8b7f4c3064a11b13cc5fe4ff/neutron_lib/exceptions/__init__.py#L438-L446

[subnet body preparation]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/api/v2/base.py#L712-L775
[subnet attributes]: https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/subnet.py#L54-L60
[subnet OverQuota exception]: https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L438-L446

[hook order]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/app.py#L27-L45

[port attribute validation]: https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/port.py#L51-L56
[direct plugin port creation]: https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/plugins/utils.py#L334-L339
[owned router interface port]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L959-L967
[unowned gateway port]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L374-L392
[unowned floating IP port]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L1545-L1572

[router creation]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L258-L339
[router availability-zone validation]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/availability_zone/router.py#L43-L66

[Floating IP creation]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L1514-L1607
[Floating IP deletion]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L1752-L1763
[IPAM pool exhaustion]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/ipam_pluggable_backend.py#L114-L148
[IPAM exception]: https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L419-L425

[security group creation]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/securitygroups_db.py#L88-L136
[security group list initialization]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/securitygroups_db.py#L165-L205
[implicit default group]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/securitygroups_db.py#L1169-L1205
[reserved group name validation]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/extensions/securitygroup.py#L198-L227
[generated-rule quota check]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver.py#L332-L355

[RBAC policy creation]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/rbac_db_mixin.py#L36-L63
[RBAC quota count]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/quota/resource.py#L34-L55
[RBAC network cascade]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/rbac_db_models.py#L95-L112
[automatic shared-network policies]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/db_base_plugin_v2.py#L483-L532
[automatic external-network policies]: https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/external_net_db.py#L104-L139

[extension create order]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L473-L512
[rule batch backend]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/db/securitygroups_db.py#L410-L505
[generated rule creation]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/db/securitygroups_db.py#L88-L135
[implicit rule callbacks]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/db/securitygroups_db.py#L1169-L1205
[callback error conversion]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/api/api_common.py#L453-L471
[Neutron request body checks]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L712-L775
[Neutron integer conversion]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L61-L76
[Neutron range validation]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L583-L618
[Neutron quota driver]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/quota/driver.py#L120-L176
[neutron-lib ProjectQuotaNotFound]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/exceptions/__init__.py#L782-L783
[Neutron quota extension controller]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py
