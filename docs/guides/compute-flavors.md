# Flavor management in the Compute sandbox

[Compute sandbox](compute.md)

An administrator creates flavors, keeps some private to chosen projects,
and sets their extra specs. Clients then see a private flavor only from a
project that was granted access. This guide follows Nova at commit
`441df858f0e2ac98f571143797c17c40e5bf21a4` and Gophercloud v2.15.0.

Use a project-scoped token with the `admin` role, such as one from
[Administrator tokens](identity.md#administrator-tokens). Every write
below is admin-only under Nova's default policy, so the
[Identity fixture](identity.md) user gets `403`. See [Compute
policy](compute-policy.md).

## Microversions

Flavor routes accept the Compute range of 2.1 through 2.104; see
[Microversions](compute.md#microversions). Set
`ServiceClient.Microversion` to `"2.55"` or later in Gophercloud, or send
`OpenStack-API-Version: compute 2.55`. `latest` selects 2.104.

From 2.55, flavor views from show, both lists, create, and update carry
`description`, which is `null` when unset. From 2.61, the views from
show, detailed list, create, and update also carry `extra_specs` when
the extra spec index policy allows it; see [Flavor extra
specs](compute-microversion-changes.md#flavor-extra-specs). From 2.75,
`swap` is `0` instead of an empty string when the flavor has no swap; see
[2.75 cleanups](compute-microversion-changes.md#api-cleanups). Extra specs
are validated from 2.86; see [Extra spec validation](#extra-spec-validation).
From 2.102, no flavor view carries
`rxtx_factor` or `OS-FLV-DISABLED:disabled`, and create refuses
`rxtx_factor`; see [2.102 changes](compute-microversion-changes.md#flavor-fields-and-name-filter).
See the [Nova
flavor view].

## Create a flavor

Use `flavors.Create` with `flavors.CreateOpts`. It sends `POST /flavors`
and Nova returns `200` with the flavor view. `name`, `ram`, `vcpus`, and
`disk` are required. `id`, `swap`, `OS-FLV-EXT-DATA:ephemeral`,
`rxtx_factor`, and `os-flavor-access:is_public` are optional, and
`description` is accepted from 2.55. Defaults are a public flavor, no
swap or ephemeral disk, and an `rxtx_factor` of `1.0`. See the [Nova
flavor create] and [Nova flavor create schema].

A missing, `null`, or zero `id` makes Nova generate a UUID. A numeric
`id` is stored as its decimal text. Nova does not grant the creating
project access to a private flavor.

An `id` or `name` that already exists returns `409` with `Flavor with ID
{id} already exists.` or `Flavor with name {name} already exists.`, with
the ID checked first. See the [Nova flavor conflicts].

Body validation follows Nova's JSON schema and returns `400` with
Nova's message for the first failing rule, for example:

- `Invalid input for field/attribute flavor. Value: {...}. 'ram' is a
  required property`, where the value is the Python form of the object.
- `Invalid input for field/attribute ram. Value: 0. 0 is less than the
  minimum of 1`.
- `An invalid 'name' value was provided. The name must be: printable
  characters. Can not start or end with whitespace.`
- `Invalid input received: ram must be an integer` for an integral float
  such as `64.0`.
- `Malformed request body` for a body that is not JSON.

A `description` before 2.55 is an additional property. See the [Nova
validation messages].

## Update the description

Use `flavors.Update` with `flavors.UpdateOpts{Description: ...}` at 2.55.
It sends `PUT /flavors/{flavor_id}` with `{"flavor":{"description":...}}`
and Nova returns `200` with the flavor view. `description` is required
and may be `null`. Below 2.55 the route returns `404` with `The resource
could not be found.`. An unknown flavor returns `404` with `Flavor {id}
could not be found.`. See the [Nova flavor update].

## Delete a flavor

Use `flavors.Delete`. It sends `DELETE /flavors/{flavor_id}` and Nova
returns `202` with no body. The flavor's access list and extra specs go
with it. Servers built from it keep their own copy of the flavor for
rebuild, snapshot, and limits, also when a new flavor takes the deleted
ID. An unknown flavor returns `404`. See the [Nova flavor delete] and
[Nova server flavor copy].

## Grant access to a private flavor

`flavors.AddAccess` sends `POST /flavors/{flavor_id}/action` with
`{"addTenantAccess":{"tenant":...}}`, and `flavors.RemoveAccess` sends
`removeTenantAccess`. Both return `200` with the remaining
`flavor_access` list of `flavor_id` and `tenant_id` pairs.
`flavors.ListAccesses` reads the same list from
`GET /flavors/{flavor_id}/os-flavor-access`. See the [Nova flavor access
controller].

| Request | Response |
|---|---|
| Grant to a project Keystone does not know | `400` `Project ID {id} is not a valid project.` |
| Grant to a public flavor from 2.7 | `409` `Can not add access to a public flavor.` |
| Repeated grant | `409` `Flavor access already exists for flavor {n} and project {id} combination.` |
| Revoke a missing grant | `404` `Flavor access not found for {n} / {id} combination.` |
| Access list of a public flavor | `404` `Access list not available for public flavors.` |
| Unknown action key | `400` `There is no such action: {key}` |
| More than one action key | `400` `Malformed request body` |

`{n}` is Nova's internal flavor number, not the flavor ID. The seeded
flavors are 1 and 2, and each created flavor takes the next number.
Before 2.7 a grant to a public flavor is recorded, and the access list
still returns `404`. See the [Nova flavor access rows] and [Nova project
check].

## Private flavor visibility

A token without the `admin` role sees public flavors and the private
flavors granted to its project. Another private flavor returns `404` with
`Flavor {id} could not be found.` from show and from extra spec reads.
Server create and resize report it as an unknown flavor. See the [Nova
flavor access filter].

The detailed and basic lists show such a token the enabled flavors it can
see and ignore `is_public`. An administrator's list uses `is_public`:

| `is_public` | Listed flavors |
|---|---|
| absent, or a true value | Public flavors and those granted to the token's project |
| a false value | Private flavors |
| `none`, any case | All flavors |

True and false values are those of oslo.utils, such as `true`, `1`,
`yes`, `false`, `0`, and `no`. Other values return `400` with `Invalid
is_public filter [{value}]`. In Gophercloud use `flavors.ListOpts` with
`AccessType` `flavors.PublicAccess`, `flavors.PrivateAccess`, or
`flavors.AllAccess`. See the [Nova flavor list filter] and [Nova flavor
list query].

## Write extra specs

| Gophercloud call | Request | Response |
|---|---|---|
| `flavors.CreateExtraSpecs` | `POST /flavors/{flavor_id}/os-extra_specs` with `{"extra_specs":{...}}` | `200`, the request body |
| `flavors.UpdateExtraSpec` | `PUT /flavors/{flavor_id}/os-extra_specs/{key}` with `{key: value}` | `200`, the request body |
| `flavors.DeleteExtraSpec` | `DELETE /flavors/{flavor_id}/os-extra_specs/{key}` | `200`, no body |

Create merges the given specs into the existing ones. Keys match
`^[a-zA-Z0-9-_:. ]{1,255}$` and values are strings of at most 255
characters or numbers. Responses echo numbers as sent, and later reads
return them as strings. An update body holds exactly one key, which must
equal the key in the URL, or Nova returns `400` with `Request body and URI
mismatch`. Deleting a missing key returns `404` with `Flavor {id} has no
extra specs with key {key}.`. See the [Nova extra spec controller] and
[Nova extra spec schema].

### Extra spec validation

From 2.86, create and update check each spec, in request order, against
Nova's extra spec validator registry after the policy check and before
the flavor lookup and the URI mismatch check. Below 2.86, any key and
value that pass the schema above are stored. A failed check returns
`400` `badRequest` with Nova's message:

| Spec | Result |
|---|---|
| Known name, such as `hw:cpu_policy`, `hw:numa_cpus.{num}`, `resources{group}:VCPU`, or `trait{group}:CUSTOM_{trait}` | The value is checked by type |
| Unknown name in a registered namespace, such as `hw:bogus` or `trait:UNKNOWN` | `Validation failed; extra spec '{key}' does not appear to be a valid extra spec.` |
| Name without `:`, or with an unregistered namespace such as `vendor:key` | Stored unchecked |

| Value type | Rule | Message |
|---|---|---|
| Integer | Python `int()`: surrounding whitespace, a sign, `_` between digits, and Unicode decimal digits; then `min` and `max` | `Validation failed; '{value}' is not a valid integer value.`, `... '{int}' is less than the min value of '{min}'.`, `... '{int}' is greater than the max value of '{max}'.` |
| Boolean | `1`, `t`, `true`, `on`, `y`, `yes`, `0`, `f`, `false`, `off`, `n`, `no`, case-insensitive and stripped | `Validation failed; '{value}' is not a valid boolean-like value.` |
| String pattern | Full match of the Python pattern, with Unicode `\d` and `\s` | `Validation failed; '{value}' is not of the format '{pattern}'.` |
| String enum | Exact member | `Validation failed; '{value}' is not one of: {a, b}.` |

Number values are checked as their string form, so `2` passes an integer
rule and `1.5` fails it. The registry holds Nova's `accel`,
`aggregate_instance_extra_specs`, `capabilities`, `hw`, `hw_rng`,
`hw_video`, `os`, `pci_passthrough`, `quota`, `resources`, `trait`, and
`vmware` validators and the unnamespaced `hide_hypervisor_id` and
`group_policy`. Standard resource classes and traits come from
os-resource-classes 1.1.0 and os-traits 3.9.0, the releases in the
[upper constraints]; `CUSTOM_` names match `[A-Z0-9_]+`. In Gophercloud,
`flavors.CreateExtraSpecs` and `flavors.UpdateExtraSpec` return a `400`
error. See the [Nova extra spec validators], [Nova extra spec validator
base], and the [Nova extra spec registry].

## Page flavor lists

`GET /flavors` and `GET /flavors/detail` order by `sort_key`, `flavorid` by
default, then by internal ID, both in `sort_dir`, `asc` by default. `limit`
caps the page at no more than 1,000, and `limit=0` returns no flavors.
`marker` starts after that flavor ID under the current order, even when the
other filters exclude it. An unknown or invisible marker returns `400`
`marker [ID] not found`. A full page has a `flavors_links` `next` link.

An unknown `sort_key` or `sort_dir`, a malformed `limit`, and a non-integer
`minRam` or `minDisk` return `400`. The last value of a repeated parameter
applies. Other parameters are ignored before 2.75 and refused from 2.75.
From 2.102, `name` filters by a regular expression and `sort_key=rxtx_factor`
returns `400`. See
the [Nova flavor list filter], [Nova flavor list query], and
[Nova flavor list schema].

## Reset

[Reset](reset.md) removes created flavors, restores deleted seed flavors,
and clears access lists and extra specs.

## Omissions

- Nova API database uniqueness may ignore letter case, depending on the
  database collation. SandStack compares IDs and names exactly.
- Flavors keep no update time or `vcpu_weight`, so sorting by `updated_at`
  or `vcpu_weight` leaves the order of internal IDs.

## Verification

Run `go test ./...`. Unit tests in `internal/app/compute` cover ID
generation, conflicts, access filtering, and reset. Raw HTTP tests in
`internal/api/server` check exact bodies for create, update, delete,
access, and extra spec writes and member refusals for each rule. A
Gophercloud v2.15.0 flow creates a private flavor, grants it, boots a
server from it, and deletes it.

[Nova flavor view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/flavors.py#L24-L75
[Nova flavor create]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L56-L112
[Nova flavor create schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py#L29-L115
[Nova flavor conflicts]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L143-L176
[Nova validation messages]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/validators.py#L286-L322
[Nova flavor update]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L114-L139
[Nova server flavor copy]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2163
[Nova flavor delete]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L40-L54
[Nova flavor access controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavor_access.py#L31-L127
[Nova flavor access rows]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L71-L92
[Nova project check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/identity.py#L26-L64
[Nova flavor access filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L277-L326
[Nova flavor list filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L197-L254
[Nova flavor list query]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L600-L656
[Nova flavor list schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py#L117-L139
[Nova extra spec controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors_extraspecs.py#L38-L149
[Nova extra spec schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors_extraspecs.py#L19-L40
[Nova extra spec validators]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/extra_specs/validators.py#L31-L61
[Nova extra spec validator base]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/extra_specs/base.py#L24-L120
[Nova extra spec registry]: https://github.com/openstack/nova/tree/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/extra_specs
[upper constraints]: https://opendev.org/openstack/requirements/src/commit/345c8eb22194bb1e67604340a4901f3522e39674/upper-constraints.txt
