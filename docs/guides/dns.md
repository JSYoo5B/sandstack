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
| `/v2/zones/{zone_id}/shares` | List, create, show, delete |
| `/v2/zones/tasks/imports` | List, create, show, delete |
| `/v2/zones/{zone_id}/tasks/export` | Create |
| `/v2/zones/tasks/exports` | List, show, delete; `/{export_id}/export` returns the zone file |
| `/v2/tlds`, `/v2/blacklists`, `/v2/tsigkeys` | List, create, show, update, delete |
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
| `PUT /_sandstack/dns/imports/{import_id}/complete` | Runs a pending import | `204`, `404`, or `409` |
| `PUT /_sandstack/dns/exports/{export_id}/complete` | Runs a pending export | `204`, `404`, or `409` |

A zone control acts on the whole zone, including every record set with a pending
change. A failed zone keeps its action and becomes `ACTIVE` with the next
change that is applied. A pending deletion cannot fail, because
[Designate's central service] removes the zone whatever the worker reports.

`POST /_sandstack/reset` removes everything the service stores and stops
holding changes.

## Imports and exports

An import takes a zone file as `text/dns`, or as the `zonefile` member of a
JSON body that may also carry `attributes`. It returns `PENDING`, and the next
read shows `COMPLETE` with the `zone_id`, or `ERROR` with a `message`. The SOA
record of the file gives the zone its email, TTL, and serial. NS records of
the origin are replaced by the pool's.

An export writes the zone's records at the time the file is read. The file is
served as `text/dns`, so a request that accepts only `application/json`
receives `406`.

While changes are held, imports and exports stay `PENDING` as well. The
content of a zone file decides whether its import fails. A zone that a held
import creates stays `PENDING` until its own change is completed.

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

The owner can also share a zone. The other project then reads the zone and all
its record sets, and creates, updates, and deletes record sets of its own in
it. Other changes to the zone receive `403`, or `404` for an administrator who
acts as the other project. The zone appears in the other project's list, but
not in its `total_count`. A share cannot be removed while the other project has
record sets in the zone or owns a zone below it, and a shared zone can only be
deleted with the header `X-Designate-Delete-Shares: true`. Only an
administrator is told that a target project does not exist, because Designate
asks Keystone with the caller's own token.

## Zone names

TLDs, blacklists, and TSIG keys need the `admin` role. As soon as one TLD
exists, a new zone has to end in a known TLD and cannot be one itself. This
holds for administrators too. A name that matches the pattern of a blacklist
is refused for everyone but administrators. Existing zones are not checked
again.

## Differences from Designate

- Every zone uses one pool with the name server `ns1.example.org.`. A
  `pool_id` in a create request is accepted and ignored, as with the default
  scheduler.
- A secondary zone keeps only its SOA record. SandStack never contacts its
  masters, so `transferred_at` stays `null`.
- Repeated records are removed in request order. Designate's order is
  unspecified.
- Zone files may hold SOA, A, AAAA, CNAME, NS, PTR, MX, SRV, NAPTR, TXT, SPF,
  CAA, SSHFP, and TLSA records and the directives `$ORIGIN` and `$TTL`. Other
  types and directives, and names outside ASCII, end the import with
  `Malformed zonefile.`
- Records of the same second are exported by name, with the SOA record first.
  Their order in Designate is unspecified.
- Blacklist patterns are Go regular expressions. Lookaround and
  backreferences, which Python has, are refused as invalid.
- TSIG keys are stored only. Nothing signs a message with them.
- `POST /v2/zones/tasks/transfer_requests` returns `405`, where Designate
  returns `500`.
- The text of an `invalid_json` error differs.
- `CATALOG` zones and the `BETWEEN` filter are not supported.
- Networking does not create records from `dns_name` or `dns_domain`.
- Not served: pools, service statuses, the abandon, transfer (`xfr`) and pool
  move tasks, and PTR records of floating IPs.

[Designate's central service]: https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py
