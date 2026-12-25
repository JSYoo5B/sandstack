# Security groups in the Networking sandbox

[Networking sandbox](network.md)

Authenticate with the [Identity fixture](identity.md) and use the
project-scoped token on the Neutron v2.0 endpoint.

Security group detail, update, and deletion decode the group ID in the
URL once. Equivalent encoded UUIDs address the same group;
double-encoded IDs retain their literal percent sequence and return
`404`. JSON names and descriptions remain literal. See [URI equivalence],
[URI decoding], the [Neutron group lookup], and [Neutron group response].

## Discover the default security group

Use `groups.List` with `groups.ListOpts{Name: "default"}` and follow the
returned ID with `groups.Get` in Gophercloud v2.15.0. The Neutron v2.0
routes are `GET /security-groups` and
`GET /security-groups/{security_group_id}` under the same endpoint.
`admin` and `service` tokens list the groups and rules of every project;
see [Networking policy](network-policy.md#administrator-access).
The project's default group is stateful and starts with four rules. Its
IPv4 and IPv6 ingress rules reference the group's own ID. The two egress
rules cover the same IP versions with no remote group. The rules have no
protocol, port range, or remote IP prefix restriction. See the [Neutron
default group] and [Neutron default rule templates].

Each project has its own default group. The primary fixture project starts
with one. Any other project gets its group the first time it lists security
groups or rules, creates a security group, creates a network, or creates a
port. The ingress rules of that group reference its own ID, so a project's
default rules never name another project's group. When an administrator filters
the group or rule list by `project_id` or `tenant_id`, the first named project
[gets its group](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L166-L189). Reset removes the default
groups of other projects and restores the fixture project's group. See the
[Neutron default group creation]. The
[rule quota](network-quotas.md#exercise-security-group-rule-quota-exhaustion)
must allow the four initial rules. Initialization failure returns `409`
without creating the group; an existing default remains readable after
its limit is lowered.

List filters accept `id`, `name`, `description`, `stateful`, `shared`, `project_id`,
and `tenant_id`. Omit `limit` for an unpaged group list; see
[page through security groups](#page-through-security-groups) for paging.
Repeated values for ordinary column filters are alternatives; `shared`
uses its first converted value. When both project
aliases are supplied, `project_id` takes precedence. After any required
initialization succeeds, a list with no matches returns `200` with an empty `security_groups` array. A missing
group returns `404` on detail. The
[tag filters](network-tags.md#filter-lists-by-tag) also apply. See the
[Gophercloud group operations].

## Share a group with another project

Use [security-group RBAC sharing](network-security-group-rbac.md) to let
another project read a group and attach it to its own ports. Sharing
retains ownership and nested rules; shared recipients cannot modify the
group. Revocation is blocked while their ports reference it. The `shared`
response and filter are relative to the requesting project.

## Filter groups by stateful mode

Set a `groups.ListOpts.Stateful` pointer to `true` or `false` to select
stateful or stateless groups. A nil pointer leaves the mode unrestricted.
Default groups start stateful. Mode updates to an unbound group affect
the next filtered list without changing its rules or other groups.
See the [Neutron stateful group attribute].

Repeated raw `stateful` values are alternatives, so either order of
`stateful=true&stateful=false` includes both modes. Other selectors must
also match, and existing project-alias precedence and tag filters remain
unchanged. Boolean conversion accepts `1`, `t`, `true`, `on`, `y`, `yes`
and `0`, `f`, `false`, `off`, `n`, `no`, ignoring case and surrounding
Python-style whitespace. See the [Neutron stateful group column] and
[Neutron boolean filter matching].

All values are converted before listing. An invalid value, including a
later repeated value, returns `400 InvalidInput` with message
`Invalid input for operation: 'maybe' cannot be converted to boolean.`
for `maybe`, and empty `detail` in the `NeutronError` wrapper. Explicit
empty values fail under the supported empty-string filtering subset.
The mode filter also applies to [paged groups](#page-through-security-groups).
This filter adds no group-sharing or port lifecycle changes. See the [Neutron boolean converter] and [oslo.utils
boolean conversion].

## Select security groups by name order

See [name-sorted group selection](network-security-group-name-sort.md) for
name-ordered pages, port assignment, and rename-driven selection. Equal
names retain ID ascending in both directions.

## Page through security groups

See [security-group pagination](network-security-group-pagination.md) for
ID-ordered pages, reverse navigation, marker handling, and assigning a
selected group to a port.

## Create and delete a security group

Use `groups.Create` with a name and optional description. The project
token determines ownership. The request returns `201` with a
`security_group` object containing one unrestricted IPv4 egress rule
and one unrestricted IPv6 egress rule. The group is stateful by default.
Pass a pointer to `false` in `groups.CreateOpts.Stateful` for a stateless
group. A raw `security_group` object can omit the name and description,
which default to empty strings. See the [Neutron custom group creation
tests] and [Gophercloud group operations].

Ordinary names can repeat and each create receives a distinct ID.
The name `default` is reserved regardless of case and returns `409`.
Use `groups.Delete` to remove a custom group and its rules. It returns
`204` with an empty body. Group detail returns `404` after deletion.
Deleting a group that a port uses returns `409 SecurityGroupInUse` with
`Security Group {id} in use.`. Deleting the project's unused default group with
the project token returns `409 SecurityGroupCannotRemoveDefault`. An
administrator can [delete it](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L266-L305),
and the project gets a new one on its next request that needs it. See the [Neutron group name tests] and [Neutron group deletion].

Group and rule deletion require an empty request body. A nonempty JSON
body or whitespace returns `400 HTTPBadRequest` and leaves the group and
its rules unchanged. See [Delete request bodies](network.md#delete-request-bodies).

## Describe a security group

Set `groups.CreateOpts.Description` or a
`groups.UpdateOpts.Description` pointer in Gophercloud v2.15.0. Omitted
updates retain the description; a pointer to an empty string clears it.
Descriptions preserve whitespace, line breaks, and literal percent and
plus characters, up to 255 Unicode code points. Null, non-string values,
and longer strings return `400 HTTPBadRequest` in the `NeutronError`
wrapper. Rejected requests preserve the group, its rules, and bound ports.
See the [Neutron description attribute], [Neutron description validator],
and [Neutron description validation].

Use `groups.ListOpts.Description` for an exact filter. Repeated raw
`description` values match any of them and combine with name, project,
and tag filters. Raw `description=` selects empty descriptions, following
Neutron with `empty-string-filtering` enabled. SandStack supports this
subset without advertising the entire extension. Query values remain
literal and do not use the body's length validator. See the [Neutron
description filter] and [Neutron description query parsing].

## Select security group attributes

`fields` on the group and rule list and detail keeps only the named
attributes, as in [Neutron field selection]. Repeat the parameter to name
several; empty values and names the resource does not have are ignored, so
a request with no matching name returns empty objects. Naming
`security_group_rules` returns the group's embedded rules whole. Attributes
the caller's policy hides stay hidden even when named. `fields` is
preserved in page links. Detail
[ignores other query parameters](network.md#extension-resource-requests).

## Update a security group

Use `groups.Update` with `groups.UpdateOpts` to change a group's name,
description, or stateful mode. It sends
`PUT /security-groups/{security_group_id}` and returns `200` with the
updated `security_group` object. Omitted fields keep their values and the
rules are unchanged. A raw request can send an empty name, which
Gophercloud omits. Ownership fields and rules cannot be updated and return
`400`. See the [Neutron group update] and [Gophercloud group operations].

A new name of `default` in any case returns `409
SecurityGroupDefaultAlreadyExists`. The default group keeps its name and
returns `409 SecurityGroupCannotUpdateDefault` when a name is supplied, but
its description and mode can change. Changing the mode of a group bound to
a port returns `409 SecurityGroupInUse`. Sending the current mode
succeeds. A rejected update changes no field. Set
`UpdateOpts.RevisionNumber` to update the group [only at that
revision](network.md#make-a-write-conditional-on-a-revision).
See the [Neutron stateful group attribute] for the mode field.

## Read security group rules

Use `rules.List` with `rules.ListOpts{SecGroupID: groupID}` and follow a
rule ID with `rules.Get`. The Neutron v2.0 routes are
`GET /security-group-rules` and `GET /security-group-rules/{rule_id}`.
They return `200` and include the same rule fields as group detail. These
standalone reads also expose `belongs_to_default_sg`. A missing rule
returns `404` `SecurityGroupRuleNotFound` with
`Security group rule {rule_id} does not exist`, and a missing group returns
`404` `SecurityGroupNotFound` with `Security group {group_id} does not exist`.
For a project member, the [owner check][rule owner check] loads the parent
group first, so creating a rule in a missing group returns this `404` even
when the rule's ports or protocol are also invalid. An administrator receives
the rule error.
A duplicate rule returns `409` `SecurityGroupRuleExists` with
`Security group rule already exists. Rule id is {rule_id}.`

Group responses embed their rules ordered by rule ID. Embedded rules also
carry `standard_attr_id` and `tags`. Their `belongs_to_default_sg` is a
boolean in group detail, create, and update responses and `null` in group
lists. Rules that Neutron creates with a group have a `null` description;
rules created through the API without one have `""`. Deleting a custom group removes its rules from both
standalone reads. See the [Neutron rule lookups] and [Gophercloud rule operations].

Standalone rule detail and deletion decode the rule ID in the URL once.
Equivalent encoded UUIDs address the same rule; double-encoded IDs return
`404`. Group IDs and descriptions in a creation body stay literal. The
standalone `belongs_to_default_sg` field and the sandbox's inline rule
projection are unchanged. See the URI rules above and [Neutron rule response].

Filter the list by ID, group ID, remote group ID, remote IP prefix,
port range minimum or maximum, protocol, description, direction,
EtherType, or either project alias. Omit `limit` for unpaged results; see
[rule pagination](network-security-rule-pagination.md) for explicit
owned-group pages and marker behavior. Repeated
values within a filter are alternatives and different filters apply
together. EtherType accepts IPv4 or IPv6 regardless of
case. An invalid EtherType returns `400`. A list with no matches returns
an empty `security_group_rules` array.

Use `rules.ListOpts.Description` for exact description matching. Repeated
raw `description` values are alternatives and combine with other
selectors. Raw `description=` follows Neutron with
`empty-string-filtering` enabled; SandStack supports this subset without
advertising the entire extension. Query values stay literal and are not
limited by the body's description validator. See the [Neutron description
filter] and [Neutron description query parsing].

Use `rules.ListOpts.RemoteGroupID` to select rules whose remote peer is a
specific group. Repeated raw `remote_group_id` values are alternatives
and combine with the other rule selectors. Unknown, inaccessible, and
malformed group IDs return an empty list; query values do not use body
UUID validation or group lookups. Comma-separated IDs remain one literal
value. An explicit empty filter matches no rules: rules without a remote
group store `null`, which does not match an empty string. This empty-value
behavior follows the supported empty-string filtering subset. Deletion
of a rule is visible in the next filtered list. See the [Neutron remote
group filter], [Neutron remote group column], [Neutron rule collection],
and [Neutron description filter].

Use `rules.ListOpts.RemoteIPPrefix` to select an address-based peer.
Bare IPv4 and IPv6 addresses become `/32` and `/128` respectively. CIDR
conversion preserves host bits: `192.0.2.7/24` matches a rule with that
stored peer, while `192.0.2.0/24` does not, even though the rule's
`normalized_cidr` is `192.0.2.0/24`. IPv6 text is canonicalized, and
IPv4-mapped IPv6 remains IPv6. Repeated prefix values are alternatives
and combine with the other selectors.

The implemented query subset accepts unzoned standard IP addresses and
numeric CIDR lengths. Lengths use decimal integer conversion, including
signs, leading zeros, surrounding whitespace, underscores between digits,
and Unicode decimal digits; `192.0.2.7/+024` therefore selects the same
peer as `192.0.2.7/24`. Decimal conversion follows the Unicode 16 repertoire
used by CPython 3.14, independently of the Go compiler version. Netmask, hostmask, and platform-dependent zone
forms are outside this subset. IPv4-compatible IPv6 response formatting
is not covered by this scenario. See the [Neutron remote prefix converter]
and [netaddr network formatting].

An explicit empty prefix matches no rules, including rules with null
remote peers. Malformed supported forms return `400 InvalidCIDR`, with
message `Invalid CIDR not-a-prefix given as IP prefix.` for
`not-a-prefix` and empty `detail` in the `NeutronError` wrapper. Any
malformed repeated value rejects the entire query. Prefix filters leave
rule lists unpaged when `limit` is omitted. See the [Neutron prefix filter], [Neutron prefix error],
and [Neutron peer filter conversion].

Use `rules.ListOpts.PortRangeMin` and `PortRangeMax` for exact stored
endpoint matching, rather than range containment. Repeated raw values
within either key are alternatives; both keys and other selectors must
match when supplied together. ICMP uses these fields for type and code,
so `port_range_min=8&port_range_max=0` can select an echo-request rule.
Rules with null bounds never match zero. The SDK omits zero-valued
options; use a raw `port_range_max=0` query to select an explicit zero.

Each query value uses integer conversion and must fall within `0..65535`.
Signs, leading zeros, surrounding whitespace, underscores, and Unicode
decimal digits follow the integer converter used above. Invalid values
reject the entire query with
`400 SecurityGroupInvalidPortValue`. For `65536`, the exact message is
`Invalid value for port 65536`, with empty `detail`; the message retains
the original text and has no terminal period. Later invalid repeated
values also reject the query. Explicit empty values fail under the
supported empty-string filtering subset. See the [Neutron port-range filters],
[Neutron port-value converter], [oslo.utils port range check], and
[Neutron port-value error].

Query conversion does not impose creation-time protocol or minimum versus
maximum relationships. Independent valid endpoints can yield an empty
list without a validation error. Lists are unpaged when `limit` is omitted, and omitted
endpoint keys leave those fields unrestricted.

Use `rules.ListOpts.Protocol` for protocol filtering. Accepted names are
lowercased, but numeric values in `0..255` retain their original query
text. Query conversion does not map a name to its number: `tcp` and `6`
select rules storing those respective values. Numeric `06` is not
rewritten to `6`. It also does not apply creation-time IPv6 ICMP alias
normalization, so `icmpv6` does not automatically select a rule storing
`ipv6-icmp`. See the [Neutron protocol query converter].

Only exact lowercase `protocol=any` converts to null and selects rules
without a protocol. `protocol=ANY` converts to the literal string `any`,
which does not select null protocols. Repeated values are alternatives;
`protocol=any&protocol=tcp` selects both null and stored `tcp` protocols.
Other selectors must also match. See the [Neutron nullable filter matching].

Query conversion accepts the native supported names; a name matches no rule
when no stored rule uses it. All repeated values are converted before listing.
Unknown names, empty values under the supported empty-string filtering
subset, and numbers outside `0..255` return
`400 SecurityGroupRuleInvalidProtocol`, with empty `detail`. The error
retains the original input and enumerates the native supported names in
order followed by integer representations `[0 to 255]`. See the
[Neutron protocol error] and [Neutron supported protocol values]. Rule
lists support the [owned-group pagination scenario](network-security-rule-pagination.md).

## Create and delete a security group rule

Use `rules.Create` on an owned group. Supply its ID and an ingress or egress
direction; every other attribute is optional. An omitted EtherType is `IPv4`,
and `IPv4` and `IPv6` are accepted in any case. The request returns `201` with
a `security_group_rule` object. Use the returned ID in standalone lookups or
read the rule through the group's detail. See the [Neutron rule attributes],
[Neutron rule creation], and [Gophercloud rule create options].

The body is checked as Neutron checks it. An unknown attribute, a read-only
attribute, a missing `security_group_id` or `direction`, or a value the
attribute converter rejects returns `400` with Neutron's error type and
message. A `project_id` other than the token's project is refused unless the
caller is an administrator, and the group must belong to the named project.

The protocol can be any name that Neutron supports or a number from `0` to
`255`. Omit it, or send null or `any`, to match any protocol. A name is stored
lowercase and a number as sent. An IPv6 rule stores `icmp` and `icmpv6` as
`ipv6-icmp` and `1` as `58`. An IPv6-only protocol on an IPv4 rule returns
`400 SecurityGroupEthertypeConflictWithProtocol`. Rules that differ only in
spelling a protocol by name or by number are duplicates. See the [Neutron rule
protocols] and [Neutron IPv6 ICMP normalization].

Restrict the remote end with an address or CIDR of the rule's IP version,
with `remote_group_id` naming an owned or
[shared group](network-security-group-rbac.md), or with
`remote_address_group_id` naming an
[address group](#rule-remote-address-groups). A
standalone address uses a host mask. Supplying more than one returns `400
SecurityGroupMultipleRemoteEntites`. A missing or inaccessible remote group
returns `404 SecurityGroupNotFound`. Deleting a group also deletes the
rules in other groups that use it as their remote group. See the [Neutron
remote validation] and [Neutron remote group cascade].

For TCP, UDP, UDP-Lite, SCTP, and DCCP, supply both port endpoints in the
range 1 to 65535. For
ICMP and IPv6 ICMP, `port_range_min` is the type and `port_range_max` is
the code, each from 0 to 255. A code without a type returns `400
SecurityGroupMissingIcmpType`. Ports without a protocol return `400`, and
so do ports with any other protocol
(`SecurityGroupInvalidProtocolForPort`).
Omitting both bounds, or supplying 1 to 65535 for any protocol, stores
null bounds. See the [Neutron rule port ranges].

The response preserves host bits in `remote_ip_prefix` and exposes the
masked network in `normalized_cidr`. Both are null for a remote group
rule, and `remote_group_id` is null for an address rule. An existing rule
with the same selectors returns `409`, regardless of description. The
comparison treats a protocol name and its number as equal, and
`0.0.0.0/0` or `::/0` as no remote address. Use `rules.Delete` to remove
an owned rule, including rules in the default group. It returns `204`
with an empty body. Reset restores the default rules. See the [Neutron
rule deletion].

Rules cannot be updated. `PUT` checks the body first and returns `400` for an
attribute other than `description`, then `404` for a missing rule. A body that
passes returns `500`, because [Neutron has no rule update to
run](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L684-L693).

### Rule remote address groups

The `security-groups-remote-address-group` extension adds
`remote_address_group_id` to rules. It is set on create only. The
[address group](network-address-groups.md) must belong to the rule's
project; `admin` may name any group. Otherwise the response is `404
AddressGroupNotFound`. An empty string is read as no group. Rules that
differ only in the address group are distinct, and rule lists accept
`remote_address_group_id` as a filter. In Gophercloud v2.15.0, set
`rules.CreateOpts.RemoteAddressGroupID`. See the [Neutron address group
rule validation] and [address group deletion].

### Describe a rule at creation

Set `rules.CreateOpts.Description` for a single rule or each rule passed
to `rules.CreateBulk`. Omitted descriptions default to an empty string.
The standalone and inline group responses preserve literal whitespace,
line breaks, percent and plus characters. Descriptions accept up to 255
Unicode code points. Null, non-string values, and longer strings return
`400 HTTPBadRequest` with the shared description validation message. See
the [Neutron description attribute], [Neutron description validator],
and [Neutron standard rule attributes].

The same validation runs for every bulk item before creation. An invalid
second description rejects the entire batch, preserving existing groups,
rules, and bound ports. See [Neutron bulk body validation], [Neutron rule
creation transaction], and [Neutron rule description storage].

## Create a rule batch atomically

Use `rules.CreateBulk` in Gophercloud v2.15.0 to add several rules to one
owned group with one request. For example, prepare SSH and HTTPS ingress
before selecting the group in a [server create](compute-servers.md):

```go
created, err := rules.CreateBulk(ctx, network, []rules.CreateOpts{
    {
        SecGroupID: groupID, Direction: rules.DirIngress,
        EtherType: rules.EtherType4, Protocol: rules.ProtocolTCP,
        PortRangeMin: 22, PortRangeMax: 22,
    },
    {
        SecGroupID: groupID, Direction: rules.DirIngress,
        EtherType: rules.EtherType4, Protocol: rules.ProtocolTCP,
        PortRangeMin: 443, PortRangeMax: 443,
    },
}).Extract()
```

The request is `POST /security-group-rules` with a
`security_group_rules` array. Each item can be a rule object directly or
wrapped in `{"security_group_rule": {...}}`. All items use the supported
single-rule fields above and belong to the same group and authenticated
project. Success returns `201` with an unwrapped `security_group_rules`
array in input order. These are the same rule fields returned by standalone
detail, including `belongs_to_default_sg`. The existing `security-group`
extension covers this operation. See [Neutron bulk rule request] and
[Neutron bulk rule response].

The whole batch succeeds or leaves the stored rules unchanged. Rule and
remote-group checks, duplicate detection, and ID reservation finish before
publication. A rejected second item leaves no first item behind, and the
group's pre-existing egress rules remain intact. SandStack models group
membership and rule metadata.

| Bulk condition | Status and error type |
| --- | --- |
| Empty or null collection | `400 HTTPBadRequest`, `Resources required`. |
| Malformed item or unsupported single-rule field | `400`, using the applicable request or rule validation error. |
| Project override by a fixture member | `400 HTTPBadRequest`. |
| More than one group with valid project ownership | `400 SecurityGroupNotSingleGroupRules`. |
| Missing parent group or missing/inaccessible remote group | `404 SecurityGroupNotFound`. |
| Foreign parent group, including a shared group | `403 PolicyNotAuthorized`; sharing does not grant rule creation. Every item passes policy before the group check. |
| Duplicate selectors within the batch | `409 DuplicateSecurityGroupRuleInPost`, `Duplicate Security Group Rule in POST.` |
| Conflict with an existing rule | `409 SecurityGroupRuleExists`, identifying the existing rule ID. |

Descriptions do not distinguish duplicate rules. The protocol and remote
address equivalences described above also apply. Remote-group validation
precedes duplicate checks; batch duplicates take precedence over conflicts
with existing rules. See [Neutron bulk rule transaction], [Neutron bulk
group constraint], [Neutron bulk duplicate checks], and [Neutron bulk errors].
Fixture members cannot override project ownership during request preparation;
see [Neutron project override check].

This flow follows Neutron `ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f` and
neutron-lib `e80ebb3510605e7f703abffad23f2b7a8d0a9c1b`, verified as their
latest upstream commits when it was added, at the implemented Neutron v2.0
API. It shares the existing single-rule protocol and selector subset.

## Default rule templates

`/v2.0/default-security-group-rules` serves the
[`security-groups-default-rules`](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/security_groups_default_rules.py#L60-L137)
extension. A new state holds four templates: IPv4 and IPv6 egress rules used by
every group, and IPv4 and IPv6 ingress rules from the group itself (`PARENT`)
used by default groups only.

Lists convert `protocol`, `ethertype`, port, CIDR, and boolean filters as rule
creation does, so `protocol=TCP` matches `tcp` and an unsupported value returns
`400`. Templates have no `revision_number`, `created_at`, or `updated_at`, so
Neutron refuses these names as unknown in a request body and as a filter.

Creating a group copies the templates selected by `used_in_default_sg` or
`used_in_non_default_sg`. Both flags and `direction` are required. Changing
templates does not change existing groups. A template naming a remote group or
address group that does not exist makes group creation fail.

Reading templates needs the `reader` role. Creating and deleting them needs
`admin`. Bulk creation is refused.

No attribute accepts an update. A body without a
`default_security_group_rule` object returns `400` first, following the
[extension rules](network.md#extension-resource-requests). `PUT` of a missing
template returns `404 DefaultSecurityGroupRuleNotFound`. For an existing one,
an empty object under that key returns `500`, because [Neutron has no update for the
plugin](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L684-L693)
to run; other callers receive `403`. A duplicate
is looked up only among templates used in non-default groups and answers 409
`DefaultSecurityGroupRuleExists`, as
[upstream does](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L557-L590).

## Default statefulness

`/v2.0/security-groups-default-statefulness` serves the
[`security-groups-default-statefulness`](https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/security_groups_default_statefulness.py)
extension, which is meant to set the `stateful` value of new groups for one
project or for the cloud. At the pinned Neutron commit the API cannot store a
setting, and SandStack answers the same way:

| Request | Response |
| --- | --- |
| `GET` of the collection | `200` with an empty `security_groups_default_statefulness` list. `id`, `project_id`, `tenant_id`, and `stateful` filter and sort. |
| `POST` with a valid `security_groups_default_statefulness` object | `500 HTTPInternalServerError` |
| `GET`, `PUT`, or `DELETE` of a setting | `404 SecurityGroupDefaultStatefulnessNotFound` |

The resource and its collection share one name, so Neutron's controller takes
[the object for a list of items](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L458-L475)
and fails before the policy check. Invalid bodies return `400` first. A group
created without `stateful` is stateful, because neutron-lib fills in
[`true`](https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/stateful_security_group.py)
before Neutron would look for a setting.

## Security group quota exhaustion

Use the [security group quota scenario](network-quotas.md#exercise-security-group-quota-exhaustion)
to observe `409 OverQuota`, delete a custom group, and retry through
Gophercloud. The default project limit is 10. A SandStack administrator
control sets deterministic limits while preserving Neutron's implicit
default-group initialization order.

## Security group rule quota exhaustion

Use the [rule quota scenario](network-quotas.md#exercise-security-group-rule-quota-exhaustion)
to observe `409 OverQuota` for single rules, one-group batches, and stock
generated rules. The default project limit is 100; a dedicated SandStack
administrator control sets deterministic limits. Deleting rules frees
capacity, while default initialization and custom-group rule creation
preserve Neutron's separate ordering and state transitions.

## Verification

Run `go test ./...` to exercise default discovery, per-project default
groups with a second fixture project, custom group and rule lifecycles,
remote group and ICMP rules, group updates, and the standalone and inline
rule views with Gophercloud v2.15.0. Raw HTTP tests
cover project scoping, invalid selectors, protocol and ICMP validation,
CIDR normalization, duplicate detection, deletion responses, and default
group creation for another project. Per-project default groups follow
Neutron commit `b30db8579b9d89d961c5c76e61026dea7a60c576`.
Bulk tests create two rules through Gophercloud, inspect standalone and
group reads, and boot a server with the group. Raw HTTP checks exercise
both item shapes, response fields, scoped errors, and atomic rejection.
Application tests also cover ID generation failures, staged ID collisions,
and detached port-range values through single and bulk reads. These checks
run against SandStack; no
reference OpenStack deployment was observed for this flow.

Group-description tests exercise SDK filtering, updates, omission, and
clearing on a group with its default egress rules and a bound port. Raw
HTTP checks cover exact validation errors, Unicode boundaries, unchanged
group/rule/port sets after rejection, literal and repeated filters, and
project isolation. These source-backed checks follow Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits, against SandStack without a reference OpenStack
deployment. See the [Neutron standard group attributes].

Encoded-group path regressions use Gophercloud and raw HTTP to read,
update, and delete a custom group. They check canonical fields and rules,
literal names and descriptions, bound-port deletion conflicts, cleanup of
the group and its rules, authorization, double encoding, and body
validation. These checks follow Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
upstream commits when added. They run against SandStack without a
reference OpenStack deployment.

Rule-description tests use SDK single and bulk creation, detail, filters,
delete and recreation, and both inline and standalone projections. They
check that duplicate selectors still conflict regardless of description.
Raw HTTP checks cover exact validation errors, Unicode limits, both bulk
item shapes with atomic rejection and retry, literal/repeated/empty
filters, and access rules. Existing ports and default rules remain
unchanged. These checks use the Neutron and neutron-lib revisions recorded
for descriptions above, against SandStack without a reference OpenStack
deployment.

Remote-group filter tests use Gophercloud and raw HTTP to select real
remote-group rules, combine repeated peers with existing selectors,
exclude null peers from empty queries, and preserve project isolation.
They check literal nonmatching values, nullable response fields,
unchanged group/port state, and deletion reflected in later lists.
These source-backed checks use Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits, against SandStack without a reference OpenStack
deployment.

Remote-prefix filter tests use Gophercloud and raw HTTP to check host
and CIDR peers, host-bit preservation, IPv6 conversion, repeated values,
combined selectors, null-peer exclusion, project isolation, exact errors,
and deletion reflected in later lists. Group and port state remain
unchanged. Parser expectations were also checked with isolated netaddr
`1.3.0`; this is a library observation, not a reference OpenStack run.
These source-backed checks use the same Neutron and neutron-lib revisions
as the remote-group tests and netaddr
`85a7b25304732785ddee31be3a644a77a243a978`, against SandStack without a
reference OpenStack deployment.

Port-range filter tests use Gophercloud and raw HTTP to check exact
endpoints, repeated-value alternatives, combined selectors, numeric
conversion, inclusive bounds, and native error bodies. They distinguish
ICMP zero from null bounds, permit ICMP type/code ordering, preserve
project isolation, and observe deletion through subsequent lists while
retaining group/port state. These source-backed checks use the same
Neutron and neutron-lib revisions as the remote-group tests and
oslo.utils `10.3.0` at `c235a42180fd192aeec6059cb3ed6c49b326f908`,
against SandStack without a reference OpenStack deployment.

Protocol-filter tests use Gophercloud and raw HTTP to select stored
names and numbers separately, select null protocols with lowercase
`any`, preserve the uppercase `ANY` distinction, combine repeated values
and other selectors, and check exact native errors. They exercise IPv6
query alias behavior, project isolation, deletion visibility, and
unchanged groups/ports. Parser unit checks cover numeric text retention
and the ordered native error tuple. These source-backed checks use the
same Neutron and neutron-lib revisions as the remote-group tests against
SandStack, without a reference OpenStack deployment.

Stateful-filter tests use explicit Gophercloud pointers to select both
modes, include initial default groups, and observe an unbound group's
mode change. Raw HTTP checks boolean spellings and whitespace, repeated
alternatives in both orders, combined selectors, exact errors including
invalid later values, project isolation, and unpaged response fields.
Group rules and bound ports remain unchanged. Shared-network filter
regressions verify its first-value selection with the same boolean
grammar. These source-backed checks
use Neutron `be191840c3d7a746ed33717b74fad1d57cbbbe6b` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits, plus oslo.utils `10.3.0` at
`c235a42180fd192aeec6059cb3ed6c49b326f908`. They run against SandStack
without a reference OpenStack deployment.

Encoded-rule path regressions use Gophercloud and raw HTTP to read and
delete a rule, compare standalone and group views, and check that only the
selected rule disappears. They also cover literal descriptions, parent-ID
body validation, authorization, double encoding, and standalone response
fields. These checks follow the same Neutron and neutron-lib revisions
listed above and run against SandStack without a reference deployment.

[Neutron field selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Neutron group lookup]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L208-L224
[Neutron group response]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L346-L377
[Neutron stateful group attribute]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/stateful_security_group.py#L40-L51
[Neutron group update]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L303-L344
[Neutron default group]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/securitygroups_db.py#L165-L224
[Neutron default group creation]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/securitygroups_db.py#L1158-L1250
[Neutron default rule templates]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/migration/alembic_migrations/versions/2023.2/expand/c33da356b165_security_group_default_rules.py#L35-L78
[Gophercloud group operations]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/security/groups/requests.go
[Neutron custom group creation tests]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/tests/unit/extensions/test_securitygroup.py#L338-L377
[Neutron group name tests]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/tests/unit/extensions/test_securitygroup.py#L515-L545
[Neutron group deletion]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L261-L300
[Neutron rule lookups]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L1046-L1099
[Neutron rule response]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L929-L963
[Gophercloud rule operations]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/security/rules/requests.go#L19-L64
[Neutron rule attributes]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/securitygroup.py#L230-L285
[Neutron rule creation]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/securitygroups_db.py#L965-L1032
[Neutron rule port ranges]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/securitygroups_db.py#L770-L819
[Neutron rule deletion]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L1101-L1128
[Gophercloud rule create options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/security/rules/requests.go#L109-L175
[Neutron rule protocols]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/extensions/securitygroup.py#L151-L167
[Neutron IPv6 ICMP normalization]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/securitygroups_db.py#L821-L888
[Neutron remote validation]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/securitygroups_db.py#L890-L913
[Neutron address group rule validation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L881-L911
[address group deletion]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_group_db.py#L181-L190
[Neutron remote group cascade]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/models/securitygroup.py#L73-L101
[Neutron bulk rule request]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/api/v2/base.py#L723-L765
[Neutron bulk rule response]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/api/v2/base.py#L549-L567
[Neutron bulk rule transaction]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/securitygroups_db.py#L415-L437
[Neutron bulk group constraint]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/securitygroups_db.py#L840-L854
[Neutron bulk duplicate checks]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/securitygroups_db.py#L995-L1014
[Neutron bulk errors]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/extensions/securitygroup.py#L94-L126
[Neutron project override check]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/attributes.py#L25-L31

[Neutron description attribute]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
[Neutron description validator]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
[Neutron description validation]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
[Neutron description filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
[Neutron description query parsing]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L123
[Neutron standard group attributes]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models/securitygroup.py#L27-L41

[Neutron standard rule attributes]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models/securitygroup.py#L64-L102
[Neutron bulk body validation]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/v2/base.py#L729-L775
[Neutron rule creation transaction]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L416-L437
[Neutron rule description storage]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L473-L485
[Neutron remote group filter]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L249-L251
[Neutron remote group column]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models/securitygroup.py#L73-L76
[Neutron rule collection]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L1046-L1083
[Neutron remote prefix converter]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L188-L195
[netaddr network formatting]: https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/ip/__init__.py#L1438-L1441
[Neutron prefix filter]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L273-L276
[Neutron prefix error]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/exceptions/__init__.py#L683-L684
[Neutron peer filter conversion]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/objects/securitygroup.py#L200-L207
[Neutron port-range filters]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L260-L267
[Neutron port-value converter]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L179-L185
[oslo.utils port range check]: https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/netutils.py#L362-L386
[Neutron port-value error]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L48-L49
[Neutron protocol query converter]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L151-L167
[Neutron nullable filter matching]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L229-L244
[Neutron protocol error]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L88-L91
[Neutron supported protocol values]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/constants.py#L235-L260
[Neutron stateful group column]: https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/neutron/db/models/securitygroup.py#L27-L40
[Neutron boolean filter matching]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L229-L250
[Neutron boolean converter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L29-L42
[oslo.utils boolean conversion]: https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L224

[rule owner check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/base.py#L42-L45
