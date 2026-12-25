# Placement

SandStack can serve the Placement API under `/placement`. The service is off by
default. Start SandStack with `SANDSTACK_PLACEMENT=true` to serve it and to list
the `placement` service in the catalog.
[ADR 0018](../decisions/0018-placement.md) records the design.

Behavior follows Placement's default configuration at the
[pinned commit][placement].

## Access

`GET /placement` shows the versions without a token. Everything else needs a
token with the `admin` or `service` role. A project reader may also read
`/usages` of their own project, and only the `service` role may use `/reshaper`.
The configured project user has neither. Use an
[administrator token](identity.md#administrator-tokens), or set an
[administrator password](identity.md#bootstrap) and sign in as `admin`:

```sh
curl -sS http://127.0.0.1:8080/placement/resource_providers \
  -H "X-Auth-Token: $ADMIN_TOKEN" -H 'OpenStack-API-Version: placement 1.39'
```

`OpenStack-API-Version: placement 1.x` selects a microversion from `1.0`, the
default, to `1.39`. `latest` selects the newest.

Gophercloud v2.15.0 reaches the service with `openstack.NewPlacementV1`. Set
`Microversion` on the service client.

## First steps

With the [`openstack` CLI set up](../../README.md#use-the-openstack-cli)
as the administrator, describe a host with a custom resource and claim it:

```sh
export OS_PLACEMENT_API_VERSION=1.39
openstack resource class create CUSTOM_GPU
HOST=$(openstack resource provider create gpu-host -f value -c uuid)
openstack resource provider inventory set "$HOST" --resource CUSTOM_GPU=2
openstack allocation candidate list --resource CUSTOM_GPU=1
CONSUMER=00000000-0000-4000-8000-000000000001
openstack resource provider allocation set "$CONSUMER" --allocation "rp=$HOST,CUSTOM_GPU=1" \
  --project-id "$(openstack project show admin -f value -c id)" \
  --user-id "$(openstack user show admin -f value -c id)" --consumer-type EXAMPLE
openstack resource provider usage show "$HOST"
```

A claim beyond the inventory fails with `409`, and so does deleting a provider in
use. Release the claim first:

```sh
openstack resource provider allocation delete "$CONSUMER"
openstack resource provider delete "$HOST"
openstack resource class delete CUSTOM_GPU
```

Placement has no hold control, because its requests finish at once.

## Resources

| Path below `/placement` | Methods | From |
| --- | --- | --- |
| `/resource_providers` | `GET`, `POST` | `1.0` |
| `/resource_providers/{uuid}` | `GET`, `PUT`, `DELETE` | `1.0` |
| `/resource_providers/{uuid}/inventories` | `GET`, `POST`, `PUT`, `DELETE` | `1.0`, `DELETE` `1.5` |
| `/resource_providers/{uuid}/inventories/{class}` | `GET`, `PUT`, `DELETE` | `1.0` |
| `/resource_providers/{uuid}/usages` | `GET` | `1.0` |
| `/resource_providers/{uuid}/allocations` | `GET` | `1.0` |
| `/resource_providers/{uuid}/aggregates` | `GET`, `PUT` | `1.1` |
| `/resource_providers/{uuid}/traits` | `GET`, `PUT`, `DELETE` | `1.6` |
| `/resource_classes` | `GET`, `POST` | `1.2` |
| `/resource_classes/{name}` | `GET`, `PUT`, `DELETE` | `1.2` |
| `/traits` | `GET` | `1.6` |
| `/traits/{name}` | `GET`, `PUT`, `DELETE` | `1.6` |
| `/allocations` | `POST` | `1.13` |
| `/allocations/{consumer_uuid}` | `GET`, `PUT`, `DELETE` | `1.0` |
| `/usages` | `GET` | `1.9` |
| `/allocation_candidates` | `GET` | `1.10` |
| `/reshaper` | `POST` | `1.30` |

A change that carries an outdated provider or consumer generation returns `409`
with the code `placement.concurrent_update`.

## Compute host

The virtual compute host is the resource provider `sandstack`. Its UUID is the
one that `/os-hypervisors` shows from microversion `2.53`.

| Class | `total` | `reserved` | `allocation_ratio` |
| --- | --- | --- | --- |
| `VCPU` | 1000 | 0 | 4.0 |
| `MEMORY_MB` | 800000 | 512 | 1.0 |
| `DISK_GB` | 600000 | 0 | 1.0 |

The provider has the traits of Nova's fake driver, and
`COMPUTE_STATUS_DISABLED` while the compute service is disabled. It belongs to
the host aggregates that contain the host. Deleting the compute service
in Compute removes it, unless a consumer other than a server uses it.

A server on the host holds the resources of its flavor under its own UUID:

- `DISK_GB` adds the root disk, the ephemeral disk and the swap rounded up to a
  gibibyte. The root disk of a server that boots from a volume does not count.
- Extra specs such as `resources:CUSTOM_GPU=1` add their class, and
  `resources:VCPU=2` replaces the amount that the flavor takes. Numbered groups
  such as `resources1:` add up, and a zero releases the class.
- `resources:PCPU` also replaces `VCPU`. The host has no `PCPU` inventory, so a
  server of such a flavor holds no CPU at all unless you add one first.
- A server holds only classes of which the host has an inventory when it claims
  them. To see a custom class, create it and add its inventory to the host
  first. Nova finds no host for a server that requests a missing class.
  SandStack creates the server and leaves the class out, since Placement cannot
  store such an allocation.
- During a resize the server holds the new flavor, and the UUID of its migration
  holds the old one. Confirming releases the old one. Reverting gives it back to
  the server. The consumer types are `COMPUTE_MIGRATION` for the migration and
  `COMPUTE_INSTANCE` for a server that got its allocation back after a revert or
  a failed resize or migration. Other servers show `unknown`.
- If a revert fails, or an administrator resets the state of a resized server,
  the migration keeps its allocation, as Nova leaves it. It stays after the
  server is deleted, until a client deletes it or SandStack is reset.
- A [failed rebuild](compute-servers.md#rebuilds-that-fail-after-acceptance)
  deletes the server's allocation until a resize or an unshelve claims again.
- Offloading a shelved server and deleting a server release everything.
  Unshelving claims again, and keeps the claim if a volume then fails it.

Compute does not ask Placement for room. Allocations, inventories, traits and
aggregates that a client changes do not affect where or whether a server is
created. A change to a server's allocations stays until the server's own
resources change.

## Differences from Placement

- A schema error shows the first line of the `jsonschema` message without the
  schema and the instance below it. Malformed JSON is described in the words of
  Go's decoder.
- Adding an inventory that exists returns `409` without the text of the
  database error.
- Lists and allocation candidates are in creation order. Placement uses the
  order of its database, and `randomize_allocation_candidates` is off in both.
- Nova also reports resources for devices, and updates a provider on a period.
  SandStack offers the three classes above, and reports around each service
  request. Extra specs that Nova turns into classes, such as
  `hw:mem_encryption`, claim nothing more. With `hw:cpu_policy=dedicated` a
  server holds `VCPU`, as in Nova when no host offers `PCPU`.
- The generations of the host and of a server's consumer rise with each change,
  but their numbers can differ from those that Nova causes.
- A search for allocation candidates stops after 100,000 candidates or 1,000,000
  steps, and returns those found so far. A step adds a provider to a combination.
  Only many granular groups over many providers of a tree reach this. Placement
  has no bound unless `max_allocation_candidates` is set.
- Unified limits are not read from Placement.

[placement]: https://github.com/openstack/placement/tree/0f8123b47fc6948164ada868907497d12da890fb
