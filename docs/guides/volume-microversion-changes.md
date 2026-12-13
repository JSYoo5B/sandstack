# Volume changes by microversion

[Block Storage sandbox](volume.md)

These behaviors apply when a request selects their
[microversion](volume.md#microversions). Set
`ServiceClient.Microversion` in Gophercloud v2.15.0 or send
`OpenStack-API-Version: volume X.Y` in a raw request. Lower
microversions keep the 3.0 behavior described in the
[volume guide](volume.md).

## Group field in volume details

At microversion 3.13 or later, the volume detail view contains
`group_id`. SandStack has no volume groups, so the value is always
`null`. The detail view is used by the create (`202`), show, update, and
detailed list responses. Below 3.13, `group_id` is absent. See the
[Cinder volume v3 view], [Cinder volume show], [Cinder volume create
response], and [Cinder volume update response].

The Gophercloud v2.15.0 `volumes.Volume` has no group field. Decode
`group_id` with `volumes.GetResult.ExtractInto` and a struct of your own,
or use a raw request. See the [Gophercloud volume result].

## Volume metadata ETags

At microversion 3.15 or later, `GET /volumes/{volume_id}/metadata`
returns the metadata document with an `Etag` header. The body is the
output of Python's `json.dumps` for `{"metadata": {...}}`: `", "` and
`": "` separators, and every character outside printable ASCII escaped as
`\uXXXX`. The response `Content-Type` is `text/html; charset=UTF-8`, as
WebOb sets for a raw response. The `Etag` value is the lowercase
hexadecimal MD5 of the body, without quotes. See the [Cinder volume
metadata ETag] and [WebOb response defaults].

SandStack writes metadata keys in ascending order. Cinder builds the map
from database rows read without an `ORDER BY`, so its key order, and
therefore its ETag, depends on the database. Treat the ETag as an opaque
value and read it from a `GET` before a conditional update.

`PUT /volumes/{volume_id}/metadata` and
`PUT /volumes/{volume_id}/metadata/{key}` accept an `If-Match` header at
3.15 or later. Each request validates its body first. With a present
`If-Match` header, it reads the volume's metadata, and a missing volume
returns `404`. If the current ETag is not in the header, the response is
`412` with an empty body and `Content-Type: text/html; charset=UTF-8`,
and the metadata is unchanged. For a single key, the ETag check runs
before the `Request body and URI mismatch` check. See the [Cinder volume
metadata updates].

`If-Match` follows WebOb's parsing. A missing or empty header, or one
that is exactly `*`, skips the check. Quoted tags preceded by the start
of the header or whitespace are compared, and weak `W/"..."` tags are
ignored. A header without any quoted tag is compared as a single raw
value, so the unquoted `Etag` value matches. `POST
/volumes/{volume_id}/metadata` and `DELETE` of a key do not check
`If-Match`. Snapshot metadata has no ETags. See [WebOb If-Match] and
[WebOb ETag pattern].

Gophercloud v2.15.0 has no volume metadata helper. Read the ETag from the
response header of `ServiceClient.Get` and send it with
`RequestOpts.MoreHeaders`.

```go
client.Microversion = "3.15"
var current struct {
    Metadata map[string]string `json:"metadata"`
}
url := client.ServiceURL("volumes", volumeID, "metadata")
response, err := client.Get(ctx, url, &current, nil)
etag := response.Header.Get("Etag")
_, err = client.Put(ctx, url, map[string]any{"metadata": map[string]string{"stage": "ready"}}, nil,
    &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}, MoreHeaders: map[string]string{"If-Match": etag}})
stale := gophercloud.ResponseCodeIs(err, http.StatusPreconditionFailed)
```

When `stale` is true, read the metadata and its ETag again before retrying.

## Forced volume deletion

At microversion 3.23 or later, `DELETE /volumes/{volume_id}` accepts a
`force` query parameter. The parameter is parsed before the volume is
looked up. Cinder accepts `1`, `t`, `true`, `on`, `y`, `yes`, `0`, `f`,
`false`, `off`, `n`, and `no` in any letter case. Any other value,
including an empty one, returns `400` with `Value '<value>' for 'force' is
not a boolean.` A repeated parameter uses its last value. See the
[Cinder volume delete], [Cinder boolean parameter], and [oslo.utils
boolean strings].

A false `force` deletes the volume as a request without the parameter
does. A true `force` looks up the volume, returns `404` if it is missing,
and then checks `volume:force_delete` and `volume:delete`. Cinder's
default policy limits `volume:force_delete` to administrators, so a
project member receives `403` with `Policy doesn't allow
volume:force_delete to be performed.` and the volume stays unchanged. An
admin token finds the volume in any project and deletes it whatever its
status, returning `202` with an empty `text/html` body, as
[`os-force_delete`](volume-administration.md#admin-actions) does. With
`cascade=true` it also deletes every snapshot of the volume. See the
[Cinder force delete policy] and the [Cinder forced deletion].

Below 3.23, `force` is ignored, as are query parameters other than
`force` and `cascade`. Cinder reads `cascade` at every microversion: a
value that is not a boolean word returns `400` with `Value '<value>' for
'cascade' is not a boolean.` before `force` is read, and `cascade=true`
also deletes the volume's snapshots when each is `available` or `error`
and belongs to the volume's project. Otherwise the volume and its
snapshots stay unchanged and the usual deletion `400` is returned. See
the [Cinder volume delete checks](https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L476-L536).

Gophercloud v2.15.0 `volumes.DeleteOpts` has only `Cascade`. Pass your
own `volumes.DeleteOptsBuilder` whose `ToVolumeDeleteQuery` returns
`?force=true` or `?force=false`. See the [Gophercloud volume delete].

## Verification

Gophercloud tests set `ServiceClient.Microversion`. They read a metadata
ETag at 3.15, update a key with it, receive `412` for a replacement with the now
stale ETag, and compare the result through `volumes.Get`. They delete a
completed volume with `force=false` at 3.23, receive `404` for an
ignored invalid `force` at 3.22, `400` for an invalid value at 3.23, and
`403` for a member's `force=true` while
the fixture volume remains. An HTTP test deletes a volume and its
snapshot with an admin token, `force=true`, and `cascade=true`. They read `group_id` through
`volumes.GetResult.ExtractInto` at 3.12, 3.13, and `latest`.

Raw HTTP checks compare the exact metadata document, `Content-Type`,
`Etag`, and version headers at 3.14 and 3.15. They cover `412` bodies and
headers, stale, weak, and comma-joined tags, schema errors before the ETag
check, the ETag check before the URI mismatch, missing volumes, the
wildcard, unconditional `POST`, and ignored `If-Match` below 3.15. Each
rejected update leaves the metadata unchanged. Deletion checks cover
`force` and `cascade` below and at 3.23, invalid and empty values before
the volume lookup, the last repeated value, `404`, the policy refusal,
and state checks for unforced deletion. Group checks compare the create,
show, update, and detailed list bodies at 3.0, 3.12, 3.13, and `latest`.
API package tests compare the metadata document and its MD5 with output
from Python's `json.dumps` and check WebOb's `If-Match` tag parsing.

These checks follow Cinder `e44a02bac805e89eacaf0cf0c0837396c1d94f75`,
verified as the latest upstream commit when added, WebOb 1.8.11, and
oslo.utils 10.3.0. They run against SandStack without a reference
OpenStack deployment.

[Cinder volume v3 view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L180-L187
[Cinder volume show]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L97-L107
[Cinder volume create response]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L475
[Cinder volume update response]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L513
[Gophercloud volume result]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/results.go#L41-L89
[Cinder volume metadata ETag]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L51-L73
[Cinder volume metadata updates]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L106-L144
[WebOb response defaults]: https://github.com/Pylons/webob/blob/1.8.11/src/webob/response.py#L154-L155
[WebOb If-Match]: https://github.com/Pylons/webob/blob/1.8.11/src/webob/etag.py#L17-L113
[WebOb ETag pattern]: https://github.com/Pylons/webob/blob/1.8.11/src/webob/descriptors.py#L213
[Cinder volume delete]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L68-L95
[Cinder boolean parameter]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/utils.py#L571-L580
[oslo.utils boolean strings]: https://github.com/openstack/oslo.utils/blob/10.3.0/oslo_utils/strutils.py#L63-L64
[Cinder force delete policy]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/volumes.py#L159-L169
[Cinder forced deletion]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L417-L519
[Gophercloud volume delete]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L169-L201
