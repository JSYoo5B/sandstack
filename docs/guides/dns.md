# DNS sandbox

SandStack serves part of the Designate v2 API when it runs with
`SANDSTACK_DNS=true`. The service is off by default. When it is on, the
catalog lists a `dns` endpoint at `/dns`, which Gophercloud's `NewDNSV2` uses.
[ADR 0016](../decisions/0016-dns.md) records the design.

SandStack runs no name server. It neither sends nor answers DNS queries, so a
zone's records can be read only through this API.

## Served operations

| Resource | Operations |
| --- | --- |
| `/v2/zones` | List, create, show, update, delete |
| `/v2/zones/{zone_id}/nameservers` | List |
| `/v2/zones/{zone_id}/recordsets` | List, create, show, update, delete |
| `/v2/recordsets` | List over all zones; `/{recordset_id}` redirects to the zone's path |
| `/v2/zones/{zone_id}/tasks/transfer_requests` | Create |
| `/v2/zones/tasks/transfer_requests` | List, show, update, delete |
| `/v2/zones/tasks/transfer_accepts` | List, create, show |
| `/v2/quotas` | Show; show, update, and reset with a project ID |
| `/v2/limits` | Show |

Validation, errors, policy, filters, sorting, and paging follow Designate's
default configuration. A `type` filter on `/v2/zones` therefore has no effect
without the `admin` role. Another path returns `404` with the type `not_found`.

## Zone and record set states

Creating, updating, or deleting returns the resource with the status `PENDING`
and the `action` under way. The change is applied right after that response,
so the next read shows `ACTIVE` and the action `NONE`, or `404` after a
deletion. A change to a record set also updates its zone. A zone whose
description alone changes stays `ACTIVE`, as in Designate.

Applying a change sets the `serial` of a primary zone to the current Unix time
and rewrites its SOA record. The managed SOA and NS record sets appear with
the zone and cannot be changed.

To observe or fail a change, hold changes first. The controls take the
SandStack administrator token in `X-SandStack-Admin-Token`.

| Control | Effect | Response |
| --- | --- | --- |
| `PUT /_sandstack/dns/hold-changes` | Keeps later changes pending | `204` |
| `DELETE /_sandstack/dns/hold-changes` | Applies later changes again; pending ones stay pending | `204` |
| `PUT /_sandstack/dns/zones/{zone_id}/complete-change` | Applies a pending or failed change | `204`, `404`, or `409` |
| `PUT /_sandstack/dns/zones/{zone_id}/fail-change` | Turns a pending create or update into `ERROR` | `204`, `404`, or `409` |

A control acts on the whole zone, including every record set with a pending
change. A failed zone keeps its action and becomes `ACTIVE` with the next
change that is applied. A pending deletion cannot fail, because
[Designate's central service] removes the zone whatever the worker reports.

`POST /_sandstack/reset` removes all zones, transfers, and quota overrides,
and stops holding changes.

## Projects

A project sees only its own zones. An administrator adds
`X-Auth-All-Projects: true` to reach every project, or
`X-Auth-Sudo-Project-ID` to act as another one. Other roles receive `403`
without a body. Gophercloud sets these through `AllProjects` and
`SudoTenantID`.

To move a zone, the owner creates a transfer request and hands its `id` and
`key` to the other project, which creates a transfer accept. A request with a
`target_project_id` can be accepted only by that project or an administrator,
and hides its key from the project.

A record set belongs to the project that created it. One that an administrator
adds to another project's zone appears in that zone's list, but not in the
zone owner's `/v2/recordsets`.

## Differences from Designate

- Every zone uses one pool with the name server `ns1.example.org.`. A
  `pool_id` in a create request is accepted and ignored, as with the default
  scheduler.
- A secondary zone keeps only its SOA record. SandStack never contacts its
  masters, so `transferred_at` stays `null`.
- Repeated records are removed in request order. Designate's order is
  unspecified.
- The `OpenStack-DNS-Hide-Counts` header is not handled. Lists always contain
  `metadata.total_count`.
- The `X-Designate-Hard-Delete` header is ignored. Designate refuses it with
  `403` for other roles than `admin`.
- `POST` and `PUT` on an unknown path below `/v2/zones/{zone_id}` return
  `404`, where Designate returns `405`.
- `POST /v2/zones/tasks/transfer_requests` returns `405`, where Designate
  returns `500`.
- The text of an `invalid_json` error differs.
- `CATALOG` zones and the `BETWEEN` filter are not supported.
- Networking does not create records from `dns_name` or `dns_domain`.
- Not served: pools, TSIG keys, blacklists, TLDs, service statuses, zone
  shares, zone imports and exports, the abandon, transfer (`xfr`) and pool
  move tasks, and PTR records of floating IPs.

[Designate's central service]: https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py
