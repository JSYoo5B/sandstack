# Quotas in the Networking sandbox

[Networking sandbox](network.md)

Use the project token from the [Identity fixture](identity.md) to read
the Neutron quota limits of the token's project and the resources it
uses. This guide follows Neutron at commit
`b30db8579b9d89d961c5c76e61026dea7a60c576` and neutron-lib at commit
`e80ebb3510605e7f703abffad23f2b7a8d0a9c1b`.

SandStack reports the limits but does not enforce them. Creating a
resource beyond a limit still succeeds.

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
| `floatingip` | 50 |
| `security_group` | 10 |
| `security_group_rule` | 100 |
| `rbac_policy` | 10 |

The key set is the resources registered by ML2, the L3 router plugin,
and the `security-group` and `rbac-policies` extensions. The values are
the defaults of Neutron's `[QUOTAS]` options. `subnetpool` has no option
of its own, so it falls back to `default_quota`, which is `-1`
(unlimited). See [Neutron quota defaults], [Neutron quota default
lookup], [Neutron ML2 tracked resources], [Neutron L3 tracked
resources], [Neutron security group quota registration], and [Neutron
RBAC quota registration].

`GET /v2.0/quotas/{project_id}/default` returns the same values, since
SandStack has no per-project overrides. See the [Neutron quota
controller].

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
- `subnetpool` and `rbac_policy` usage is always `0`, because SandStack
  has no subnet pools or RBAC policies.
- `reserved` is always `0`, because SandStack makes no reservations.

See [Neutron detailed quotas], [Neutron no-lock usage], and [Neutron
row count].

## Read another project's quotas

SandStack fixture tokens carry only the member role. Neutron checks the
`get_quota` policy when the requested project is not the token's project,
and its default rule requires the admin role or the manager role. So
`GET /v2.0/quotas/{other_project_id}` and its `/default` path return
`403`:

```json
{"NeutronError":{"type":"PolicyNotAuthorized","message":"get_quota is disallowed by policy","detail":""}}
```

The details path does not use the policy. It requires an admin context
and returns `403` with an `AdminRequired` error, `User does not have
admin privileges: Only admin is authorized to access quotas for another
project.` See the [Neutron quota policies], [Neutron quota details
controller], and [neutron-lib AdminRequired].

## Refused operations

`GET /v2.0/quotas` lists every project's quotas and always checks
`get_quota`, so it returns the same `403` as above. `PUT` and `DELETE`
on `/v2.0/quotas/{project_id}` check `update_quota` and `delete_quota`,
which require the admin role. They return `403` with
`update_quota is disallowed by policy` or
`delete_quota is disallowed by policy`, for every project ID, before the
body is read. See the [Neutron quota controller] and [Neutron quota
policies].

SandStack returns `400` for query parameters on the quota reads.

## Verification

Run `go test ./...`. Unit tests check the default limits, the usage
counts for project resources, gateway and floating IP ports, the
external network, another project, and that reading quotas does not
create the default security group. A Gophercloud test checks that
usage grows after creating a network, subnet, and port, that an
additional fixture project reads its own usage, and that the primary
project's requests for that project return `403`. A raw HTTP test checks
the exact bodies and refusals against the pinned Neutron source. No
reference deployment was observed.

[Neutron quota controller]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/quotasv2.py#L51-L131
[Neutron quota details controller]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/quotasv2_detail.py#L47-L62
[Neutron quota policies]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/conf/policies/quotas.py#L27-L83
[Neutron quota defaults]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/conf/quota.py#L31-L110
[Neutron quota default lookup]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/quota/resource.py#L94-L102
[Neutron ML2 tracked resources]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/plugins/ml2/plugin.py#L294-L301
[Neutron L3 tracked resources]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/services/l3_router/l3_router_plugin.py#L129-L130
[Neutron security group quota registration]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/securitygroup.py#L320-L329
[Neutron RBAC quota registration]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/rbac.py#L142-L149
[Neutron detailed quotas]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/quota/driver.py#L79-L118
[Neutron no-lock usage]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/quota/driver_nolock.py#L96-L98
[Neutron row count]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/quota/resource.py#L346-L361
[Neutron gateway port]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/l3_db.py#L377
[Neutron floating IP port]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/l3_db.py#L1549
[neutron-lib AdminRequired]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/exceptions/__init__.py#L85-L94
[Gophercloud quotas]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/quotas/requests.go#L9-L21
