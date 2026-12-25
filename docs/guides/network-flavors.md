# Service flavors in the Networking sandbox

[Networking sandbox](network.md)

SandStack serves Neutron's `flavors`, `l3-flavors` and `service-type`
extensions as an ML2/OVN deployment without configured `service_providers`
does. Gophercloud v2.15.0 has no calls for these resources, so send the
requests directly under `/network/v2.0`. Behavior follows the [flavor
storage], [flavor policies], [flavor definition] and [OVN router drivers].

## Service providers

`GET /service-providers` returns the one provider such a deployment has:

```json
{"service_providers":[{"service_type":"L3_ROUTER_NAT","name":"ovn","default":true}]}
```

`service_type`, `name` and `driver` filter the list, and [Neutron ignores other
keys](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/servicetype_db.py#L31-L32). Any `default` filter matches
nothing, because Neutron compares the query text with a boolean. Project
readers may list providers.

## Flavors and service profiles

A query key that the list cannot filter on, on flavors or service
profiles, returns `400 HTTPBadRequest`.

| Operation | Request |
| --- | --- |
| Manage flavors | `/flavors`, `/flavors/{id}` |
| Manage service profiles | `/service_profiles`, `/service_profiles/{id}` |
| Associate a profile | `POST /flavors/{id}/service_profiles` with `{"service_profile":{"id":"..."}}` |
| Show or remove an association | `GET` or `DELETE /flavors/{id}/service_profiles/{profile_id}` |

Administrators create, change and delete both resources and their
associations. Project readers may also read flavors. Other callers get an
empty service profile list.

A flavor requires `service_type`, which names a loaded plugin type such as
`L3_ROUTER_NAT` and cannot change. `service_profiles` is validated but not
stored on create or update; use the association requests. A profile needs
`driver` or a non-empty `metainfo`, and the only known driver is
`neutron.services.ovn_l3.service_providers.ovn.OvnDriver`. A profile bound to
a flavor cannot be changed or deleted (`409 ServiceProfileInUse`), and a
flavor used by a router cannot be deleted (`409 FlavorInUse`).

As in Neutron, a new association answers
`{"service_profile":{"id":"<flavor id>"}}` and showing one answers
`{"service_profile":{}}`. Listing `/flavors/{id}/service_profiles` or
`/flavors/{id}/next_providers` returns `500`, because the plugin implements
neither list. So does a `null` `enabled`, or an object or array
`metainfo`, which the database cannot store. For a profile, driver, emptiness,
binding and lookup refusals come first. Other `metainfo` scalars are stored as
text; `0` and `false` still count as empty without a driver.

`PUT /flavors/{id}/service_profiles/{profile_id}` cannot change an association.
An `id` in the body is read-only (`400`), and an empty body answers `500`
once the association is found, as in
[Neutron's controller](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L633-L665).

`POST /flavors/{id}/service_profiles` also takes
`{"service_profiles":[{"id":"..."}]}` and answers
`{"service_profiles":[{"id":"<flavor id>"}]}`. Every item is validated first.
If a later association fails, the earlier ones stay: [Neutron's bulk undo]
removes by the returned ID, which is the flavor's.

## Create a flavored router

`POST /routers` accepts `flavor_id`, and router bodies report it. It cannot
be updated. The flavor's first profile selects the provider:

| Condition | Response |
| --- | --- |
| Unknown flavor, including `null` | `404 FlavorNotFound` |
| Flavor without a profile | `404 FlavorServiceProfileBindingNotFound` |
| Disabled profile | `503 ServiceProfileDisabled` |
| Profile without the OVN driver | `404 ServiceProfileDriverNotFound` |

[Neutron's bulk undo]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L402-L436
[flavor storage]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/flavors_db.py
[flavor policies]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/flavor.py
[flavor definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/flavors.py
[OVN router drivers]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/ovn_l3/service_providers/driver_controller.py
