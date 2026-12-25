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
| `GET /loadbalancers/{id}/stats` | Returns the summed counters of its listeners. |
| `PUT /loadbalancers/{id}/failover` | Returns `202`. Needs an administrator. |
| `GET`, `POST /listeners` and `GET`, `PUT`, `DELETE /listeners/{id}` | Manages listeners. `/listeners/{id}/stats` returns its counters. |
| `GET`, `POST /pools` and `GET`, `PUT`, `DELETE /pools/{id}` | Manages pools. |
| `GET`, `POST /pools/{id}/members` and `GET`, `PUT`, `DELETE /pools/{id}/members/{id}` | Manages members. |
| `PUT /pools/{id}/members` | Replaces the members and returns `202`. `additive_only=true` keeps those not listed. |
| `GET`, `POST /healthmonitors` and `GET`, `PUT`, `DELETE /healthmonitors/{id}` | Manages health monitors. |
| `GET`, `POST /l7policies` and `GET`, `PUT`, `DELETE /l7policies/{id}` | Manages the L7 policies of listeners. |
| `GET`, `POST /l7policies/{id}/rules` and `GET`, `PUT`, `DELETE /l7policies/{id}/rules/{id}` | Manages the rules of a policy, at most 50. |
| `GET /quotas` and `GET`, `PUT`, `DELETE /quotas/{project_id}` | Manages quotas. `/quotas/{project_id}/default` shows the defaults. |
| `GET`, `POST /flavors` and `GET`, `PUT`, `DELETE /flavors/{id}` | Manages flavors. |
| `GET`, `POST /flavorprofiles` and `GET`, `PUT`, `DELETE /flavorprofiles/{id}` | Manages the provider settings behind flavors. |
| `GET`, `POST /availabilityzones` and `GET`, `PUT`, `DELETE /availabilityzones/{name}` | Manages availability zones. |
| `GET`, `POST /availabilityzoneprofiles` and `GET`, `PUT`, `DELETE /availabilityzoneprofiles/{id}` | Manages the provider settings behind availability zones. |
| `GET /providers` | Lists `amphora` and its alias `octavia`. |
| `GET /providers/{name}/flavor_capabilities` and `GET /providers/{name}/availability_zone_capabilities` | Lists the settings that profiles can hold. |

## First steps

With the [`openstack` CLI set up](../../README.md#use-the-openstack-cli),
build a load balancer on the seeded public subnet:

```sh
openstack loadbalancer create --name web --vip-subnet-id public-subnet
openstack loadbalancer listener create --name http --protocol HTTP --protocol-port 80 web
openstack loadbalancer pool create --name app --listener http --protocol HTTP --lb-algorithm ROUND_ROBIN
openstack loadbalancer member create --address 192.0.2.10 --protocol-port 8080 app
openstack loadbalancer status show web
```

[Hold an operation](#provisioning-states) to see it pending, then fail it:

```sh
LB=$(openstack loadbalancer show web -f value -c id)
CONTROL=http://127.0.0.1:8080/_sandstack/load-balancer
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/hold-operations"
openstack loadbalancer set --description changed "$LB"
openstack loadbalancer show "$LB" -c provisioning_status
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/loadbalancers/$LB/fail-operation"
curl --fail -X DELETE -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/hold-operations"
```

The load balancer is now in `ERROR`. Delete it with its children:

```sh
openstack loadbalancer delete --cascade "$LB"
```

## VIP port

A create names a `vip_port_id`, `vip_subnet_id`, or `vip_network_id`. Unless the
request gives a port, SandStack creates one named `octavia-lb-<id>` with device
owner `Octavia` and device ID `lb-<id>`. Deleting the load balancer deletes that
port. It keeps a port that the client supplied or whose device owner has changed,
as it does when the port becomes the subport of a trunk. When Networking refuses
to delete the port, for example because it is the parent port of a trunk, the
load balancer stays in `ERROR` without its children and can be deleted again.
`vip_sg_ids` replaces the security groups of either port. An address in use returns `409`.

The addresses in `additional_vips` are on the same port. A `port_id` given there
is ignored, and that port stays as it is.

Work on the load balancer itself changes the port when it finishes, not when the
request is answered. An update whose port is gone leaves the load balancer in
`ERROR`. A failover, or a creation that is still pending, builds a new port at
the same address, and ends in `ERROR` when that address is taken. See Octavia's
[load balancer flows] and [VIP allocation].

## Requests that Octavia misreads

- An unknown query argument on a create, update, or delete returns `400`, as it
  does on the status tree, counters, and single quotas. Lists and other views
  ignore it.
- A body without its resource, such as `{}`, usually fails with `500`. A listener
  update and a new L7 rule return `400`. A member batch returns `409` while the
  load balancer is changing.
- A null `max_retries_down` in a new health monitor fails with `500`.
- Octavia's API does not limit `delay`, `timeout`, `url_path`,
  `expected_codes`, `persistence_timeout`, `connection_limit` or
  `hsts_max_age` to what its database holds: 32-bit integers, 2048
  characters of path and 64 of codes. Beyond that a new health monitor or
  pool fails with `500`, a new listener with `400` that blames `protocol`,
  and an update with `500`.
- A null `client_authentication` returns `400` on a listener without a client CA,
  also when it is new. It sets `NONE` on the others.
- A new listener keeps a null `connection_limit`, `hsts_include_subdomains`, or
  `hsts_preload`. An update sets the default instead.
- A null `lb_algorithm` or `tls_enabled` in a pool update fails with `500`, as
  does a null session persistence type in a new pool.
- A null `tags` in an update changes nothing. It removes the tags of an L7 policy
  or rule.
- An update can give any listener a client CA. Only server certificates depend on
  the protocol.
- A null `alpn_protocols` leaves a pool without any. A listener gets the default
  ones.
- A health monitor can lose its `http_version` and keep its `domain_name`.
- One more segment below a resource is taken for an argument. `GET` returns the
  resource without attributes, and `PUT` returns `400`.
  `DELETE /loadbalancers/{id}/true` deletes the load balancer with its children,
  as do `1`, `t`, `on`, `y`, and `yes` in any case. Any other last segment
  deletes one that has none.
- `/loadbalancers/{id}/failover` lists all load balancers for `GET` and creates
  one for `POST`.

## Create a whole tree

`POST /loadbalancers` accepts `listeners` and `pools`, with members and a health
monitor inside a pool and L7 policies with their rules inside a listener. A
listener's `default_pool` and a policy's `redirect_pool` are either a full
definition or the name of a pool in the same request. Every pool in the request
needs a `name`, also one defined inside a listener or a policy. A refused request creates
nothing.

## Flavors and availability zones

An administrator stores provider settings as a JSON string in the `flavor_data`
or `availability_zone_data` of a profile, and creates a flavor or an availability
zone from the profile. A create selects them with `flavor_id` and
`availability_zone`. A disabled or unknown one returns `400`, as does a
`provider` other than the one in the flavor's profile.

| Setting | Check and effect |
| --- | --- |
| `loadbalancer_topology` | `SINGLE` or `ACTIVE_STANDBY`. No effect. |
| `compute_flavor`, `amp_image_tag` | Must exist in Compute, or on an active image in any project. Another project's `community` image does not count. |
| `sriov_vip` | The load balancer shows the `vip_vnic_type` `direct` and refuses `vip_sg_ids`. |
| `allow_member_sriov` | Members can set `request_sriov`, also inside a whole tree, and show the `vnic_type` `direct`. |
| `compute_zone`, `management_network` | Must exist in Compute and Networking. |
| `volume_zone` | Not checked. |
| `valid_vip_networks` | Must exist in Networking. Other VIP networks return `400`, except for the `management_network` of the same zone. With an empty list and a `management_network`, only that network is allowed. |

An unknown setting or a wrong type returns `501`, and a resource that does not
exist returns `500`. A flavor, availability zone, or profile in use cannot be
deleted and returns `409`. Neither can the settings of a profile in use change.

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

The quotas for policies and rules follow Octavia's counters. Once a project has
created one with a request of its own, those created inside a whole tree are not
counted. Rules that are deleted with their policy, and policies and rules that are
deleted with their listener or load balancer, stay counted.

## TLS references

Listeners and pools name certificates by reference. With
`SANDSTACK_KEY_MANAGER=true`, SandStack looks them up in its
[Key Manager](key-manager.md) and returns `400` with
`Could not retrieve certificate` and the references it cannot use. Without the
Key Manager, references are stored and never checked.

Only the last part of a reference, its UUID, and the `/secrets` or `/containers`
before it matter. The caller must be able to change the access list of
everything a reference names, because Octavia adds its own user there.

| Reference | Check |
| --- | --- |
| `default_tls_container_ref`, `sni_container_refs`, and `tls_container_ref` to a container | A `certificate` container with a PEM certificate and the RSA or EC key that belongs to it. A passphrase must decrypt the key. Intermediates are PEM or PKCS7. |
| The same to a secret | The secret exists. Octavia expects a PKCS12 bundle there, and SandStack does not read it. |
| `client_ca_tls_container_ref` and `ca_tls_container_ref` | A secret with a PEM certificate. |
| `client_crl_container_ref` and `crl_container_ref` | A secret with a PEM revocation list that the CA signed. |

An update checks the server certificates that it names, and the CA and
revocation list that apply after it. Later changes in the Key Manager do not
affect a load balancer.

## Provisioning states

A create, update, or delete is answered with `PENDING_CREATE`,
`PENDING_UPDATE`, or `PENDING_DELETE`, and the next request sees the finished
result. While a load balancer is pending, a change to it or to anything below it
returns `409`. A load balancer in `ERROR` accepts only a delete or a failover.

Hold operations to observe the pending states. All controls on this page take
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

Everything answers unless a control says otherwise. An enabled load balancer,
listener, L7 policy, or L7 rule is `ONLINE`. A pool is `ONLINE` when an online
listener uses it. A member is `NO_MONITOR` without a health monitor and `ONLINE`
with one, or `DRAINING` when its weight is 0. Disabled resources are `OFFLINE`.

| Request | Result |
| --- | --- |
| `PUT /_sandstack/load-balancer/members/{id}/operating-status` | Makes a member fail its health checks with `{"operating_status": "ERROR"}`, or pass them with `ONLINE`. |
| `PUT /_sandstack/load-balancer/listeners/{id}/statistics` | Replaces the counters `bytes_in`, `bytes_out`, `active_connections`, `total_connections`, and `request_errors`. A missing counter becomes 0. |

Both return `204`, `400` for another body, and `404` for an unknown resource. The
first returns `409` when no enabled health monitor checks the member, when its
pool is `OFFLINE` because no online listener uses it, or when the load balancer
is not `ACTIVE`.

A failing member makes its pool and load balancer `DEGRADED`. They become `ERROR`
when no member of the pool works. Disabled members and those with a weight of 0 do
not count as working, with or without a health monitor. For `UDP` and `SCTP` pools
a weight of 0 still counts, and a pool with only disabled members stays `ONLINE`.
A listener keeps its status, as Octavia does not derive it from pools.

## Lists

Lists accept `limit`, `marker`, `page_reverse`, `sort` or `sort_key` with
`sort_dir`, `fields`, `project_id`, the tag filters `tags`, `tags-any`,
`not-tags`, and `not-tags-any`, and the resource's own attributes. Other
parameters return `400`. A page holds at most 1000 entries.

A deleted load balancer still works as a `marker` for seven days, so a client can
delete one page of load balancers and then ask for the next. The marker of any
other deleted resource returns `400`. A marker only gives a position in the
order, so it may name a resource of another project, or a member or rule of
another pool or policy. The list never shows that resource.

## Access

A project's `reader` can read its resources and its `member` can change them.
Another project's load balancer returns `403`. An administrator sees every
project, sets quotas, manages flavors, availability zones, and their profiles, reads
provider capabilities, and starts a failover. Every project can read flavors and
availability zones. Limits are unlimited (`-1`) until an administrator sets them,
and `null` unsets one again. `GET /quotas` shows unset limits as `null`. A create
over a limit returns `403`.

## Differences from Octavia

- A PKCS12 secret is accepted whatever it holds, even without a payload. Octavia
  refuses one that it cannot read or that needs a passphrase.
- Private keys in the OpenSSH or DSA formats, or encrypted other than with
  AES-CBC and PBKDF2 or OpenSSL's traditional scheme, are not compared with their
  certificate.
- One request spends at most 4,000,000 rounds of PBKDF2 on encrypted keys. A key
  that needs more than are left is not compared either.
- A certificate with an elliptic curve other than the NIST ones, such as
  `secp256k1`, is refused.
- An unreadable client CA or revocation list is refused with SandStack's own
  explanation of the error.
- Octavia's user is not added to the access lists of secrets and containers.
- Failures that Octavia passes on from its database, such as a flavor with an
  unknown profile, return `500` with a shorter message.
- Octavia's security group and the amphorae with their ports are not created.
- Broken regular expressions in L7 rules are refused with Go's explanation of
  the error. Python constructs that Go lacks, such as lookarounds, are accepted
  without a check.
- `text/xml` bodies return `415`. Octavia reads them, although it only answers in
  JSON.
- A path below `/loadbalancers/{id}/failover` returns `404`. Octavia serves all
  load balancers there again.
- An `id` in the query of an update or delete is accepted without effect. Octavia
  uses it instead of the one in the path.

## Not supported

- `rules` in `POST /l7policies`, and `l7policies` or `default_pool` in
  `POST /listeners`. They return `500`, as Octavia only handles them inside a
  whole tree. More than 50 `rules` return `409`.
- Amphora administration.

[controllers]: https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers
[request types]: https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/types
[load balancer flows]: https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/load_balancer_flows.py#L52-L492
[VIP allocation]: https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/network/drivers/neutron/allowed_address_pairs.py#L599-L708
[policy rules]: https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/policies
