# Select a security-group rule from paged results

Use Gophercloud v2.15.0 `rules.ListOpts` with `SecGroupID` set to an
owned group, a positive `Limit`, and optionally `Marker`. Results are
ordered by ID ascending. Existing rule filters continue to apply.
The SDK follows `security_group_rules_links` next URLs. Select a rule
from the first page and delete it with `rules.Delete`; subsequent pages
and inline group detail reflect its removal while ports retain the same
group binding.

Positive-limit markers anchor independently of list filters. A stored
foreign rule can also serve as a marker, but foreign rules are not
returned. A missing marker is ignored. This differs from group pagination,
where a private foreign group marker is ignored. A raw
`page_reverse=true` query returns the preceding window or the last window
without a valid marker. Both directions display ID ascending. The pinned
SDK has no rule `PageReverse` field.

Zero or omitted limits return all matches and ignore markers and reverse
navigation. Negative, noninteger or repeated limits, repeated markers,
and repeated reverse flags return `400 BadRequest` in the `NeutronError`
wrapper. Sorting remains unsupported in this scenario. Empty lists return
`{"security_group_rules":[]}`.

Next and previous links are absolute and retain the original filters and
repeated query values. They appear when matching rows remain in those
directions. Empty and unpaginated responses omit the links field. This is
SandStack's existing actual-remaining-matches subset; native helpers may
emit a successor for a final full page.

Standalone paged rules retain `belongs_to_default_sg`: true for membership
in the default group, false for a custom group. Inline group rules retain
their existing projection. Default-group initialization is unchanged.
Paged reads and rule deletion leave an armed
[parent-network detail failure](network.md#fail-the-next-network-detail-read)
pending. The next network detail read fails once and its retry sees
current state. No rule detail-failure control is added.

## Source and verification

The baseline is Neutron `67bc7d90880916d27afca40ac976fd6435888fdf`
and neutron-lib `e41f4032161fb41dcef9c751c015592ebe769734`, checked
against their latest default branches when added. The [rule collection]
ensures the default group and uses object pagination with admin context.
The [object pager] resolves markers through an [object lookup], explaining
foreign anchors and ignored missing IDs. The [pagination helper] appends
ID ascending, and the [query helper] implements marker windows and reverse
presentation. The [standalone mapping] includes default-group membership
from the [synthetic field].

Native [response policy filtering] follows pagination and can underfill
broad cross-project pages. This scenario supports explicit owned-group
selection and preserves SandStack's existing project-visible result set;
it does not claim complete cross-project or shared-group policy pagination
parity. The `pagination` extension remains unadvertised for that reason.

Real Gophercloud requests against SandStack cover full pages, first-page
rule selection and deletion, complete rule metadata, updated inline group
rules, unchanged port binding, missing markers and independent parent503
followed by retry. Raw HTTP checks cover forward/reverse windows,
filter-excluded markers, retained query values, default-membership fields,
empty/unpaginated lists and rejected options. Application tests cover
foreign anchors, default-group membership and detached pointer fields.
These source-backed local checks do not include a reference OpenStack
deployment.

[rule collection]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L1045-L1083
[object pager]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/base.py#L132-L141
[object lookup]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/db/api.py#L24-L35
[pagination helper]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
[query helper]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L297-L375
[standalone mapping]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L929-L952
[synthetic field]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/securitygroup.py#L221-L227
[response policy filtering]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/pecan_wsgi/hooks/policy_enforcement.py#L148-L197
