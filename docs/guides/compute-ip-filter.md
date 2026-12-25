# Find a server by fixed IPv4 substring

Set Gophercloud v2.15.0 `servers.ListOpts.IP` to a fixed IPv4 address or
substring and combine it with the existing name, status, image, flavor
and checkpoint selectors. Both `servers.List` and `ListSimple` use current
allocated fixed addresses before creation-ordered pagination. Select a
matching server, rename it, or update its bound port's fixed IP through
Neutron and observe membership change on the next list.

This scenario follows Nova's backend path when Neutron advertises
`ip-substring-filtering`, as SandStack does. Nova validates a nonempty
regular-expression string, then sends its value as Neutron
`fixed_ips=ip_address_substr=<value>`. The matching operation is
`LIKE('%operand%')` over fixed allocations. The fallback Nova regex
matching mode used without that extension is outside this scenario.

| Operand | Selection in this mode |
| --- | --- |
| `10.20.0.3` | Fixed addresses containing those literal digits and dots. |
| `10.20.` | Fixed addresses containing that prefix text. |
| `%` | Allocated fixed addresses, since `%` matches any sequence. |
| `_` | Allocated fixed addresses, since `_` matches one character. |
| `^10.20.0.3$` or `.*` | Literal anchor or asterisk text; ordinary IPv4 addresses do not contain it. |

Neutron trims Python-style surrounding whitespace from the operand.
A nonempty whitespace-only input passes regex validation, then becomes an
empty substring matching allocated addresses. A raw empty `ip=` fails
validation. Ports without a fixed address do not add candidates. A matching unbound
port contributes an empty device ID: it selects no server, while ordinary
marker validation still runs. Device-owner types are unrestricted during candidate lookup;
returned servers retain the existing project and predicate checks.
Floating-IP associations are not traversed, so a server's floating address
alone does not select it.

Candidate resolution reads live network state before compute paging.
If it finds no matching ports, the response is an empty `200` before marker
lookup, including with an unknown marker. If candidates exist, ordinary
[server marker rules](compute-pagination.md) apply. Next URLs retain the
original untrimmed `ip` string. Existing detailed/basic projections and
creation-time descending, UUID-ascending ordering are unchanged.

## Validation and independent reads

Empty and invalid ordinary regex inputs return `400`; for example,
`ip=` gives
`Invalid input for query parameters ip. Value: . '' is not a 'regex'`
and `ip=[` gives
`Invalid input for query parameters ip. Value: [. '[' is not a 'regex'`.
The bounded subset uses Go regex syntax validation, as for the existing
name/flavor selectors; exotic Python regex forms and complete schema
error rendering remain outside claims. The last of repeated
`ip` values applies. A value with a
backslash selects nothing when it also needs a character that no address
holds, as `10\.0\.0\.\d+` does with its `+`. Any other backslash, as in
`10\.20`, returns `400` with `The IP filter does not support backslash
escaping.`, because MySQL and PostgreSQL read it as an escape in `LIKE` and
SQLite does not. IPv6 selection uses the
separate [`ip6` filter](compute-microversion-changes.md#ipv6-list-filter)
from microversion 2.5.

Lists, renames and port updates leave a scheduled
[server detail failure](compute-faults.md#fail-the-next-detail-read)
pending. One subsequent detail read fails, and retry sees current name
and addresses. A held detail snapshot remains independent of live list
selection. This scope covers owned hosted ACTIVE-server flows; it does
not claim build-request, cell0 or cross-cell address-search parity.

## Source and verification

The source baseline is Nova `20e4cd8ba54b624cddadc720573483972b8ff528`,
Neutron `67bc7d90880916d27afca40ac976fd6435888fdf` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, checked against their
latest default branches when added. The [Nova schema] and [validator]
validate regex syntax. The [selection path] returns early on no candidates;
the [Neutron request] sends the substring selector and collects device IDs.
The [converter] strips surrounding whitespace, and the [ML2 predicate]
compares allocated fixed addresses with SQL LIKE.

Real Gophercloud requests against SandStack cover both server list views,
fixed-address and substring selection, pages, actual first-page selection,
rename, live port-address movement, complete metadata and independent
detail503 followed by retry. Raw HTTP checks cover literal/LIKE operands,
Python whitespace, floating-address exclusion, no-match-before-marker,
unbound-port marker precedence, qualified and projectless page links,
projection fields and invalid input.
Application tests cover network-query ownership, UUID-set conjunction,
live allocation changes, scope, stale details and independent failures.
These source-backed local checks do not include a reference OpenStack
deployment.

[Nova schema]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/servers.py#L680-L682
[validator]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/validation/validators.py#L37-L53
[selection path]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3174-L3206
[Neutron request]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3332-L3350
[converter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L118-L148
[ML2 predicate]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/plugins/ml2/plugin.py#L2617-L2629
