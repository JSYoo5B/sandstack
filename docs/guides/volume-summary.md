# Summarize project volumes

[Block Storage sandbox](volume.md)

Use the project token and endpoint from the [Block Storage
sandbox](volume.md). `GET /volumes/summary` returns the number of volumes
in the token's project and their total size. It exists from Block Storage
microversion 3.12, and from 3.36 the response also lists the distinct
metadata values of those volumes. Both microversions are served only when
the request selects them within the [advertised
maximum](volume.md#microversions). See the [Cinder summary controller]
and the [Cinder microversion history].

Gophercloud v2.15.0 has no summary helper in
`openstack/blockstorage/v3/volumes`. Set `ServiceClient.Microversion` and
call `ServiceClient.Get` with `ServiceClient.ServiceURL("volumes",
"summary")`; the client sends the version in `OpenStack-API-Version`.

## Response

The response is `200` with a `volume-summary` object.

| Key | Microversion | Value |
|---|---|---|
| `total_count` | 3.12 or later | Number of the project's volumes |
| `total_size` | 3.12 or later | Sum of their sizes in GiB |
| `metadata` | 3.36 or later | Each metadata key mapped to an array of its distinct values |

```json
{"volume-summary": {"total_count": 3, "total_size": 7,
  "metadata": {"env": ["prod"], "tier": ["bronze", "gold"]}}}
```

A project without volumes receives `total_count` and `total_size` of `0`
and, at 3.36 or later, an empty `metadata` object. See the [Cinder summary
view].

## Counted volumes

The summary covers every volume of the token's project, whatever its
status, including `creating` and `error` volumes. A deleted volume and its
metadata leave the summary. Another project's volumes never appear. Cinder
counts the volumes that are not deleted with a project filter for a
non-admin token and collects the distinct key and value pairs of the
metadata rows of those volumes. Deleting a volume also marks its metadata
deleted. See the [Cinder summary query] and [Cinder volume deletion].

The summary includes only user metadata. Admin metadata such as the
[read-only flag](volume.md#set-the-volume-read-only-flag) is not listed.
Cinder returns the distinct values in database order; SandStack sorts the
values of each key in ascending order.

## Query parameters

The summary ignores every query parameter. Cinder copies the query into
filters, drops the options a non-admin token may not use, honors
`all_tenants` only for an admin token, and does not pass the remaining
filters to the query. SandStack serves only project tokens, so a filter,
sort key, pagination parameter, or `all_tenants` returns the same summary.
See the [Cinder filter stripping] and the [Cinder summary API].

## Errors

Below microversion 3.12 the request returns Cinder's generic `404`
`itemNotFound` with the message `The resource could not be found.` and
the negotiated `OpenStack-API-Version` header. Authentication, project
scope, and microversion negotiation follow the [Block Storage
sandbox](volume.md#microversions). Cinder authorizes the summary with
`volume:get_all`, which allows any reader of the project, so a project
token always passes. See [Cinder version dispatch] and the [Cinder volume
list policy].

`PUT` and `DELETE` on `/volumes/summary` keep addressing a volume with
the ID `summary`, which returns `404`.

## Verification

These rules follow Cinder `e44a02bac805e89eacaf0cf0c0837396c1d94f75`,
verified as the latest upstream commit when added. The application tests
count volumes in every status, sizes, distinct metadata, deletion, and
another project's volumes, and an empty project. A Gophercloud v2.15.0
test reads the summary at 3.11, 3.12, 3.36, and `latest`. HTTP tests check
the exact bodies and version headers at 3.0, 3.11, 3.12, 3.35, 3.36, and
`latest`, that query parameters do not change the body, that a second
project sees only its own volumes, that a deleted volume leaves the
summary, and that `PUT` and `DELETE` on the path still address a volume.

[Cinder summary controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L223-L245
[Cinder microversion history]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/microversions.py#L64-L112
[Cinder summary view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L51-L66
[Cinder summary query]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2757-L2804
[Cinder volume deletion]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2108-L2147
[Cinder filter stripping]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/api_utils.py#L69-L84
[Cinder summary API]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L688-L703
[Cinder version dispatch]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1001-L1010
[Cinder volume list policy]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/volumes.py#L109-L128
