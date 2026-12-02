# Select servers by their current image reference

Set `servers.ListOpts.Image` in Gophercloud v2.15.0 to select servers with
a stored image reference. Authenticate with the [Identity fixture](identity.md)
and discover the Compute v2 client as in the [Compute guide](compute.md).

```go
opts := servers.ListOpts{
    Image: imageID,
    Name: "^image-choice-", Status: "ACTIVE", Limit: 1,
}
pages, err := servers.List(client, opts).AllPages(ctx)
```

The image condition combines with the existing name, status and project
conditions. It works with detailed `servers.List` and basic
`servers.ListSimple`, including [marker pagination](compute-pagination.md).
Detailed results keep their full server fields; basic results remain ID,
name and links. Page links retain the image query value.

## Literal references and empty values

The query compares the stored image reference. It does not look up the
image in Glance, validate it as a UUID, parse an operator, or extract an ID
from a URL. For modern UUID-backed servers, supply that UUID. A URL or
path containing the same UUID, `eq:<uuid>`, `in:<uuid>`, or a regex-looking
value such as `.*` remains literal and does not select those servers.
An unknown image value returns `200` with an empty server list.

An omitted image condition is unrestricted. A raw `image=` instead
selects the empty stored reference used by SandStack's volume-backed
servers. This is different from the omitted condition. Gophercloud omits
an empty `ListOpts.Image`, so use raw HTTP or a list-options builder to
send an explicit empty value.

SandStack accepts one `image` value, alongside the other single-value
server selectors. Repeated image parameters return `400` in this subset;
native Nova's duplicate-value handling is not claimed. The implementation
compares literal strings. Backend-specific SQL collation, including case
and trailing-space padding, is outside the source-backed comparisons here.

## Rebuilds and independent failures

Rebuild an image-backed server to a different active image using the
existing [rebuild flow](compute-servers.md#rebuild-a-server). Subsequent lists move it from
the original image's selection to the new image's selection. Its original
creation time still determines its page position; the rebuild's update
time does not move it ahead of newer servers. Failed rebuild validation
leaves the original image membership intact.

The filter reads live server state. Lists do not consume a pending server
[detail failure](compute-faults.md#fail-the-next-detail-read), and live
selection can differ from a [retained detail response](compute-faults.md#make-a-detail-read-stale).
Filtering also leaves a pending [Glance metadata failure](image.md#fail-the-next-image-metadata-read)
untouched, including when an unknown image query returns no servers.

## Source and verification

The baseline is Nova `20e4cd8ba54b624cddadc720573483972b8ff528`,
verified as the latest default-branch commit for this scenario. The
[server query] copies raw GET parameters; the [compute mapping] maps
`image` directly to `image_ref`; and the [database filter classification]
and [scalar equality filter] apply equality rather than regex matching.
This scenario exercises ordinary canonical UUID references and the local
empty reference without claiming every database collation or historical
reference representation.

Gophercloud tests select both paginated views, upload a second Glance
image, rebuild one server, and check changed membership, preserved creation
order, full successful metadata and a pending detail failure on another
server. Raw HTTP tests check structural literal nonmatches, an unknown
image, empty versus omitted conditions on an actual volume-backed server,
page-query retention, repeated-value rejection and an independent Glance
failure. Application tests check project/name/status conjunction, failed
and successful rebuilds, live versus stale reads and empty references.
Run `go test ./...` to execute these source-backed checks against
SandStack. No reference Nova deployment or database collation comparison
was run for this scenario.

[server query]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L193-L201
[compute mapping]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3140-L3162
[database filter classification]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/db/main/api.py#L1826-L1838
[scalar equality filter]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/db/main/api.py#L2013-L2047
