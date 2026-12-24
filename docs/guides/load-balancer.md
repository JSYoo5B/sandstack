# Load Balancer sandbox

SandStack can serve Octavia's v2 API. It is off by default. Start SandStack with
`SANDSTACK_LOAD_BALANCER=true` to serve it at `/load-balancer` and to add a
`load-balancer` entry to the catalog. Gophercloud v2.15.0 reaches it with
`openstack.NewLoadBalancerV2`. The behavior follows Octavia's
[controllers], [request types], and [policy rules].

No traffic is balanced. The API keeps the resources, their states, and a VIP
port in the [Networking sandbox](network.md).

Paths below are relative to `/load-balancer/v2.0/lbaas`. `/load-balancer/v2`
and both roots without `lbaas` reach the same resources.
`GET /load-balancer/` lists the API versions without a token.

| Request | Result |
| --- | --- |
| `GET`, `POST /loadbalancers` | Lists load balancers, or creates one with its VIP port and returns `201`. |
| `GET`, `PUT`, `DELETE /loadbalancers/{id}` | Shows, changes, or deletes one. `DELETE` takes `cascade=true`. |
| `GET /loadbalancers/{id}/status` | Returns the status tree. `/statuses` is the same. |
| `GET /loadbalancers/{id}/stats` | Returns counters, which are always zero. |
| `PUT /loadbalancers/{id}/failover` | Returns `202`. Needs an administrator. |
| `GET`, `POST /listeners` and `GET`, `PUT`, `DELETE /listeners/{id}` | Manages listeners. `/listeners/{id}/stats` returns zero counters. |
| `GET`, `POST /pools` and `GET`, `PUT`, `DELETE /pools/{id}` | Manages pools. |
| `GET`, `POST /pools/{id}/members` and `GET`, `PUT`, `DELETE /pools/{id}/members/{id}` | Manages members. |
| `PUT /pools/{id}/members` | Replaces the members and returns `202`. `additive_only=true` keeps those not listed. |
| `GET`, `POST /healthmonitors` and `GET`, `PUT`, `DELETE /healthmonitors/{id}` | Manages health monitors. |
| `GET`, `POST /l7policies` and `GET`, `PUT`, `DELETE /l7policies/{id}` | Manages the L7 policies of listeners. |
| `GET`, `POST /l7policies/{id}/rules` and `GET`, `PUT`, `DELETE /l7policies/{id}/rules/{id}` | Manages the rules of a policy, at most 50. |
| `GET /quotas` and `GET`, `PUT`, `DELETE /quotas/{project_id}` | Manages quotas. `/quotas/{project_id}/default` shows the defaults. |
| `GET /providers` | Lists `amphora` and its alias `octavia`. |

## VIP port

A create names a `vip_port_id`, `vip_subnet_id`, or `vip_network_id`. Unless the
request gives a port, SandStack creates one named `octavia-lb-<id>` with device
owner `Octavia` and device ID `lb-<id>`. Deleting the load balancer deletes that
port. It keeps a port that the client supplied or whose device owner has changed,
as it does when the port becomes the subport of a trunk. When Networking refuses
to delete the port, for example because it is the parent port of a trunk, the
load balancer stays in `ERROR` without its children and can be deleted again.
`vip_sg_ids` replaces the security groups of either port. An address in use returns `409`.

## Create a whole tree

`POST /loadbalancers` accepts `listeners` and `pools`, with members and a health
monitor inside a pool and L7 policies with their rules inside a listener. A
listener's `default_pool` and a policy's `redirect_pool` are either a full
definition or the name of a pool in the same request. A refused request creates
nothing.

## L7 policies

A policy belongs to an `HTTP` or `TERMINATED_HTTPS` listener. `position` counts
from 1. A new policy goes to the given position, or to the end without one, and
the other policies move so that no gap remains.

`action` is `REJECT`, `REDIRECT_TO_POOL`, `REDIRECT_TO_URL`, or
`REDIRECT_PREFIX`. Setting `redirect_pool_id`, `redirect_url`, or
`redirect_prefix` selects the matching action and clears the other targets.
Redirects to a URL answer with `redirect_http_code`, which is `302` unless the
request sets it.

A listener uses the pool of a policy when the policy is enabled and has at least
one rule. The pool then appears in the listener's part of the status tree. A pool
that a policy names cannot be deleted and returns `409`.

## Provisioning states

A create, update, or delete is answered with `PENDING_CREATE`,
`PENDING_UPDATE`, or `PENDING_DELETE`, and the next request sees the finished
result. While a load balancer is pending, a change to it or to anything below it
returns `409`. A load balancer in `ERROR` accepts only a delete or a failover.

Hold operations to observe the pending states. The controls take
`SANDSTACK_ADMIN_TOKEN` in the `X-SandStack-Admin-Token` header.

| Request | Result |
| --- | --- |
| `PUT /_sandstack/load-balancer/hold-operations` | Holds later operations. |
| `DELETE /_sandstack/load-balancer/hold-operations` | Stops holding later operations. |
| `PUT /_sandstack/load-balancer/loadbalancers/{id}/complete-operation` | Finishes the held operation. |
| `PUT /_sandstack/load-balancer/loadbalancers/{id}/fail-operation` | Fails the held operation. |

The last two return `404` for an unknown load balancer and `409` for one without
a pending operation. A failed operation on the load balancer itself leaves it in
`ERROR`. A failed operation on a listener, pool, member, health monitor, L7
policy, or L7 rule leaves only that resource in `ERROR`, except that a failed
listener creation leaves every listener of the load balancer in `ERROR`. A
finished failover returns all children to `ACTIVE`. [Reset](reset.md) removes
everything and stops holding.

## Operating statuses

The statuses are those of a deployment in which everything answers. An enabled
load balancer or listener is `ONLINE`. A pool is `ONLINE` when an online
listener uses it. An enabled L7 policy or rule is `ONLINE`. A member is
`NO_MONITOR` without a health monitor and `ONLINE` with one. Disabled resources
are `OFFLINE`.

## Lists

Lists accept `limit`, `marker`, `page_reverse`, `sort` or `sort_key` with
`sort_dir`, `fields`, `project_id`, the tag filters `tags`, `tags-any`,
`not-tags`, and `not-tags-any`, and the resource's own attributes. Other
parameters return `400`. A page holds at most 1000 entries.

## Access

A project's `reader` can read its resources and its `member` can change them.
Another project's load balancer returns `403`. An administrator sees every
project, sets quotas, and starts a failover. Limits are unlimited (`-1`) until
an administrator sets them, and a create over a limit returns `403`.

## Differences from Octavia

- References to TLS containers are stored and never fetched, so a missing
  certificate is not reported.
- Octavia's security group and the amphorae with their ports are not created.
- `port_id` in `additional_vips` is ignored in requests.
- A body without its resource wrapper, such as `{}`, returns `400`. Octavia
  fails with `500` after it has looked up the resource.
- L7 policies and rules created inside a whole tree always use up quota for later
  creates. Octavia leaves them out when it already counts others of the project.
- Broken regular expressions in L7 rules are refused with Go's explanation of
  the error. Python constructs that Go lacks, such as lookarounds, are accepted
  without a check.
- XML bodies return `415`. Octavia reads them.
- A path below a resource that is not listed above, such as
  `/loadbalancers/{id}/other`, returns `404`. Octavia routes some of these to the
  resource itself, where `DELETE` can delete it. `/loadbalancers/{id}/failover`
  returns `404` for methods other than `PUT`, although Octavia lists or creates
  load balancers there for `GET` and `POST`.
- An unknown query argument on a create, update, or delete is ignored. Octavia
  returns `400`.

## Not supported

- `rules` in `POST /l7policies`, and `l7policies` or `default_pool` in
  `POST /listeners`. They return `500`, as Octavia only handles them inside a
  whole tree.
- Flavors, flavor profiles, and availability zones. Naming one in a create
  returns `400`.
- Amphora administration and provider capabilities.
- Members or health monitors that fail their checks, and statistics.

[controllers]: https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers
[request types]: https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/types
[policy rules]: https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/policies
