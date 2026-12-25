# Image sandbox

Use the Image sandbox to test an application that follows a Nova server's
image reference, reads its metadata, and downloads the image data.
Authenticate with the [Identity fixture](identity.md), read the
[Compute fixture](compute.md), and take its `image.id`. Use Gophercloud's
`NewImageV2` to discover the public `image` endpoint in `RegionOne` and
`images.Get` to read that ID. The image is public, so every project can read it.

See [Glance response request IDs](image-request-ids.md) to distinguish a
metadata read, an injected failure, and an explicit retry. See the
[Image policy](image-policy.md) for the role checks on every route.

The unversioned `/image/` URL returns the v2 discovery document, with
`v2.15` as `CURRENT`; see the [API version](image-import.md#api-version)
section. Use `GET /image/v2/images/{image_id}` with `X-Auth-Token` for
metadata.

The discovery endpoints answer a project member as Glance does without
multiple stores, unified limits, or the `admin` or `service` role:

| Request | Status | Response |
| --- | --- | --- |
| `GET /image/v2/info/import` | `200` | `glance-direct` as the only import method |
| `GET /image/v2/info/stores` | `404` | `Multi backend is not supported at this site.` |
| `GET /image/v2/info/stores/detail` | `404` | `Multi backend is not supported at this site.` |
| `GET /image/v2/info/import/detail` | `403` | `You are not authorized to complete import_info_detail action.` |
| `GET /image/v2/info/usage` | `200` | `{"usage": {}}` |

With the `admin` or `service` role, `GET /image/v2/info/import/detail`
returns `200` with the import methods and an empty `plugins` list. See the
[Glance discovery controller].

A method no operation serves returns `405` with Glance's `Allow` value after
authentication. As in Glance, `Allow` for the location listing names only
`POST`, and other methods on an image's tasks or on `info/usage` match no
route. A request that matches no route returns `404`, or `501` for a method
other than `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, and `DELETE`. A chunked
`GET` or `DELETE` is not treated as carrying a body. See the
[Glance unmatched requests].
`DELETE /image/v2/stores/{store_id}/{image_id}` returns `404`, because the
single default store has no store identifiers. `GET` on its `/tempurl` path
returns `404` for the same reason, and other methods there return `405` with
`Allow: GET`. See the [Glance routes], [Glance store deletion], and
[Glance temporary URL].

[Glance schema validation]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/schema.py#L39-L45
[Glance image factory]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/domain/__init__.py#L48-L80
[Glance unmatched requests]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/wsgi.py#L204-L221
[Glance routes]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/router.py
[Glance temporary URL]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L1049-L1051
[Glance store deletion]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L966-L969
[Glance list filter messages]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1811-L1830

Metadata GET, PATCH, and DELETE decode the image ID path segment once.
Escaping an unreserved character in the ID addresses the same image; a
double-escaped ID does not. Responses retain canonical `self`, `file`, and
`schema` links. As in Glance, these links start at `/v2/` and omit the
endpoint's `/image` path, because Glance does not know where it is mounted.
Resolve them against the Image endpoint, as Gophercloud does for `next`.
Image `created_at` and `updated_at` are UTC with second precision, such as
`2026-11-28T01:02:03Z`. Filters and ordering still use the stored
sub-second time. PATCH values, such as a name containing `%2F`, remain literal.
See the [Glance metadata show controller] and [Glance update serializer].

## First steps

With the [`openstack` CLI set up](../../README.md#use-the-openstack-cli), upload
an image and download it again:

```sh
echo 'made-up data' > demo.raw
openstack image create --disk-format raw --container-format bare --file demo.raw demo
openstack image save --file copy.raw demo
```

[Fail its next download](image-data.md#fail-the-next-image-download). The client
reports the `503` and retries by itself:

```sh
FAULT=http://127.0.0.1:8080/_sandstack/image/images/$(openstack image show demo -f value -c id)/unavailable-download
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$FAULT"
openstack image save --file copy.raw demo
```

Delete the image and the files:

```sh
openstack image delete demo
rm demo.raw copy.raw
```

[Hold an import](image-import.md#hold-an-import) to keep an image `importing`.

## Create a queued image

Use `images.Create` in Gophercloud v2.15.0 with a nonempty `Name` and the
token of any fixture project. It sends `POST /images` with an
`application/json` body. The image defaults to `shared` visibility, as in
Glance. Set `Visibility` to `private`, `shared`, or `community` to choose
another. The optional `container_format` and `disk_format` accept the
default Glance `image_format` values listed in
[Image formats](image-data.md#image-formats). The response is
`201` with a `queued` image owned by the authenticated project. Its
`Location` is the request origin followed by `/v2/images/{image_id}`, as
Glance builds it from the request host. Omitted formats, size, virtual
size, checksum, `os_hash_algo`, and `os_hash_value` are `null`. Image
detail and list responses keep these keys with `null` until the image has
data. Gophercloud v2.15.0 returns both hash keys in `Image.Properties`.
See the [Glance create reference], [Glance image defaults], [Glance image
serializer], and [Gophercloud image create options].

Create reads a JSON body whatever its `Content-Type`. An array body returns
`403` when it names a read-only attribute such as `self`, and `500`
otherwise. `min_disk` and `min_ram` accept integral numbers such as `2.0`. A
fractional value fails the image schema with `400`. A negative value returns
`400` with `Invalid value '-1' for parameter 'min_disk': Cannot be a negative
value`, after the policy check. See the [Glance create deserializer] and the
[Glance image minimums].

Read the new image through `images.Get` and find it in `images.List`.
Images that Nova creates from [server snapshots](compute-snapshots.md)
also carry additional properties, which appear as top-level string fields
and in Gophercloud's `Image.Properties`. Set
`images.CreateOpts.Properties` to record them at creation, as described in
[Custom properties on create](image-properties.md#custom-properties-on-create).
Use [string annotation updates](image-properties.md) to add, replace, or
remove a supported custom property after creation.
Cinder creates `shared` images when it [uploads a
volume](volume-upload-image.md).
A file request for a queued image returns `204` with an empty body.
Creating an image leaves the startup fixture and its download controls
intact. A [sandbox reset](reset.md) removes queued images.
The create operation accepts the optional name, ID, tags, visibility,
formats, capacity minimums, the protection flag,
[`os_hidden`](#hide-an-image-from-the-default-list), custom properties, and an
`owner` that only an `admin` token may set to another project, as described in
[Create an image for another
project](image-policy.md#create-an-image-for-another-project). An image
created without a name has a `null` name. An ID must be a hyphenated UUID; an
ID that a present or deleted image holds returns `409`. `null` is accepted for
the name, owner, formats, `kernel_id`, and `ramdisk_id`, both on create and in
a `PATCH`; a `null` custom property keeps its key. Other attributes refuse it
with the schema's `400`. See the [image schema] and [create controller].
A `public` request
returns `403` unless the token has the `admin` role, because Glance
reserves public images for administrators.
Invalid values return `400`, and an unknown field with a string value is
stored as a custom property. See the [Glance visibility policies].
Create checks the image schema first. When several attributes fail it, the
response names the attribute whose name sorts last, base or custom, and a
tag item only when no attribute fails, the last failing item first. This is
the [jsonschema error choice]. A `locations` list whose entries are not
objects with `url` and `metadata` also returns `400`, after the attributes
and tags. The reserved names and the encryption properties
come next, and the policy after them. Only then does a read-only attribute
such as `status`, or `locations`, return `403`. See the [Glance schema
validation] and [Glance image factory].
A missing body returns `Body expected in request.`, a body that is not JSON
returns `Malformed JSON in request body.`, and a scalar returns `Unexpected
body type. Expected list/dict.`, each with `400`, as in the [Glance JSON
deserializer].

Set `images.CreateOpts.MinDisk` in GiB and `MinRAM` in MiB to record the
image's minimum capacity requirements. Both default to zero and are
returned by create, detail, and list. A negative, null, or non-integer
value returns `400`. See the [Glance capacity requirements].

See [Changing image boot requirements](image-minimum-updates.md) to update
these values with the owning project's token and observe their effect on
subsequent image-backed volume requests.

### Upload a queued image file

See [Upload a queued image file](image-data.md#upload-a-queued-image-file).
For an image created without formats,
[complete its formats while queued](image-format-updates.md) before upload.

### Stage and import a queued image

See [Image import in the Glance sandbox](image-import.md).

### Read the tasks of an imported image

See [Glance tasks in the image sandbox](image-tasks.md). The public Tasks
API returns `410`.

### Delete an image

Use `images.Delete` on an image owned by the fixture project. It sends
`DELETE /images/{image_id}` and receives `204` with an empty body. The
image disappears from the list, and subsequent detail, download, or
delete requests for its ID return `404`. A list request with that ID as
its marker returns `400`, except to an administrator, for whom the list
continues after the deleted image as in Glance. See the [Glance delete reference] and
[Gophercloud image delete].

Deleting the startup image also removes its stored bytes from the
download path and clears its pending download failure. The Nova server
keeps the same image ID. A [sandbox reset](reset.md) restores the startup
image and its file and removes all client-created images.

### Protect an image from deletion

Set `images.CreateOpts.Protected` to a pointer to `true` when creating an
image, or use `images.ReplaceImageProtected{NewProtected: true}` in
`images.Update`. The update sends one JSON Patch `replace` for
`/protected` and returns `200` with the updated image. Detail and list
responses expose the same flag. The default is `false`. An explicit
protection value must be a JSON boolean. See the [Glance protection tests]
and [Gophercloud image protection].

A protected image returns `403` on deletion and remains readable with
its existing metadata and bytes. Set `NewProtected: false` to allow
deletion again. See the [Glance protected image error].

## Image visibility across projects

Each image records its owning project and a visibility. A project token
sees an image when it owns it, when the image is `public` or `community`,
or when the image is `shared` and the project is a
[member](image-members.md) in any status. Detail, download, and member
requests for an image the project cannot see return `404`, and a list
marker that names it returns `403`. The startup image is `public` and
belongs to the primary [Identity fixture](identity.md) project, so an
[additional fixture](identity.md#additional-identities) project can read it
but not change it. See the [Glance image visibility check].

Only a `member` of the owner project or an `admin` token changes an image.
Update, delete, and upload requests from another project return `403` when
that project can see the image and `404` otherwise; an update of an image
the project cannot see explains `No image found with ID <image_id>`. Only
an `admin` token [changes the owner](image-policy.md#change-the-owner).
Any `member` downloads the data of an image its project can see. See the
[Image policy](image-policy.md) for the role checks and administrator
access.
See the [Glance image policy enforcement] and the [Glance image policy
defaults].

Use `images.UpdateVisibility{Visibility: visibility}` in
`images.UpdateOpts` to change an owned image between
`private`, `shared`, and `community`. It sends one JSON Patch `replace`
for `/visibility` and returns `200` with the updated image. A `public`
value returns `403` without the `admin` role, and other values return
`400`. Members of an image that leaves `shared` lose access until it
returns to `shared`. See the
[Glance visibility policies] and [Gophercloud image visibility update].

The create defaults, visibility, and list filter behavior follow
`openstack/glance` commit `3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, the
latest commit when cross-project images were implemented. Role checks,
ownership, and administrator access follow the [Image
policy](image-policy.md) baseline.

## List and filter images

Use `GET /image/v2/images` with a project token to list the images that
project can see. By default the list contains the project's own images,
public images, and `shared` images whose membership the project accepted.

Use the [`os_distro` and `os_version` annotation filters](image-distro-filter.md)
to select images by their current distribution and version strings while
retaining these visibility rules and the other supported selectors.
Another project's `community` images appear only with a visibility
filter, as described in [Filter by visibility and
membership](#filter-by-visibility-and-membership). In Gophercloud v2.15.0,
call `images.List` with `images.ListOpts`.
Set `Name`, `Status`, or both for exact matching. Both fields must match
when supplied together. Use a bare value or the `eq:` prefix. For example,
`?name=fixture-image&status=eq:active` selects the fixture while it is
active. The list reflects status changes immediately after deactivation or
reactivation. See the [Glance list reference], [Glance image list filters],
and [Gophercloud image list options].

Use [name alternatives](image-name-filter.md) with an `in:` expression to
select several exact names, including quoted names containing commas.
Repeated `name` parameters use the last raw value and retain it once in
page links.
Use [status alternatives](image-status-filter.md) to select several lifecycle
statuses and observe selection change after an upload. Repeated `status`
parameters likewise use the final raw value.

Pass `Tags` in `images.ListOpts` to require tags. Gophercloud sends each
entry as a separate `tag` query value. For example, `?tag=ready&tag=approved`
requires both tags. SandStack trims surrounding whitespace on each query
value before matching. Tag filters combine with `name` and `status` when
present. See the [Glance list reference] and [Glance tag filters].

Set `images.ListOpts.ID` to an ID or `eq:<id>` for an exact match.
Use `in:<id>,<id>` to match any listed ID. Double quotes can enclose
an individual operand, and spaces outside quotes remain part of the
value. The ID filter combines with the name, status, and tag filters.
An unknown ID or empty operand matches no image. Unsupported operators and
malformed quotes return `400`, and a repeated `id` uses its last value. See the
[Glance ID filters] and [Glance filter operands].

The response includes `images`, a `first` link that preserves the filters,
and a `schema` link. As in Glance, the links keep one value per query key,
the last one, in the order the keys first appear in the request, so a
repeated `tag` keeps only its final value. A query with no matches returns `images: []`. A name or status
operator other than `eq:` or `in:` returns `400`. Repeated `visibility` and
`member_status` keys combine their values, as [image list
queries](image-list-queries.md#filter-by-property-or-attribute) describe.
See [image list queries](image-list-queries.md) for property and attribute
filters and sort keys, and the [Glance image list serializer]. An unknown
`visibility` returns `400` `Invalid visibility value: {value}`, and an unknown
`member_status` returns `400` `Invalid status: {value}`. See [Glance list
filter messages].

### Select images by creation time

Use [creation-time selection](image-created-at-filter.md) to choose an
active image by a checkpoint before booting a server. Creation and update
conditions combine with AND.

### Poll images by update time

Use [updated-at polling](image-updated-at-filter.md) to select images by
a checkpoint, combine the time condition with other selectors, and retain
creation-order pagination after metadata updates.

### Filter images by byte size

Use `size_min` and `size_max` for inclusive metadata-size bounds. Unknown
`null` sizes do not match, while known zero-byte and staged images can.
The pinned SDK needs an explicit list-options builder to send its `int64`
size fields. See [Filter images by byte size](image-size-filters.md) for
query rules, the tested builder, pagination, and verification.

### Select images by disk and container format

Set `images.ListOpts.ContainerFormat` and `DiskFormat` to select a boot
image by its stored formats. Both fields must match when supplied
together and combine with the other implemented selectors. Use a plain
value, `eq:<value>`, or `in:<value>,<value>`. For example,
`container_format=bare&disk_format=in:raw,qcow2` selects either disk
format in a bare container. Existing [volume-to-image
uploads](volume-upload-image.md) can supply raw images alongside images
created through Glance. See the [Glance format comparisons].

An `in:` operand can be quoted, with commas inside quotes kept in the
value. Spaces outside quotes and backslashes remain literal. Query
operands do not use the creation schema's format enum validation;
unknown format names return an empty list. Empty operands, including
`eq:` and `in:""`, do not match images whose format is `null`. Omitting
the field leaves it unrestricted. See the [Glance format operands].

Only the last repeated value of each format key is parsed. An earlier
invalid value followed by a valid value succeeds; an invalid final value
returns `400`. Unknown operators and malformed quotes use the native
filter explanation, such as `Unable to filter by unknown operator 'gt'.`.
The `first` and `next` links retain each format key's final raw value
exactly once, together with the other supported query settings.

### Filter images by owner

Set `images.ListOpts.Owner` to a project ID for literal owner equality.
It combines with existing filters and narrows the images already visible
to the requesting project. Private images remain hidden from other
projects, shared images still require the selected membership status,
and nonowned community images retain their default list exclusion.
Application visibility also permits public images before the owner
condition is applied. See the [Glance owner equality] and [Glance owner
visibility conditions].

Owner values do not use comparison operators, UUID validation, or the
body's length restrictions. `owner=eq:<id>` and `owner=in:<id>,<id>` are
literal owner strings. Unknown, malformed, overlong, or explicitly empty
values match no image in the sandbox. The SDK omits an empty `Owner`, so
use raw `owner=` to send an explicit empty value.

Repeated owner parameters use the last value, including a final empty
value. The `first` and `next` links contain that final owner exactly once,
while retaining the other supported query settings. Marker access is
checked before owner filtering, as described in [Page through the image
list](#page-through-the-image-list). See [Glance owner query handling],
[WebOb repeated parameter lookup], and [Glance image list serializer].

### Filter protected images

Send `protected=true` to list protected images or `protected=false` to
select unprotected images. Omitting the key leaves protection
unrestricted. The filter combines with the existing visibility, owner,
format, tag, name, and status conditions. Protection changes affect the
next list. See the [Glance protected list filter].

Gophercloud v2.15.0 has no `Protected` field in `images.ListOpts`; use its
`ListOptsBuilder` interface to add the query while retaining other
options. For example:

```go
type protectedListOpts struct {
    images.ListOpts
    Protected *bool
}

func (opts protectedListOpts) ToImageListQuery() (string, error) {
    base, err := opts.ListOpts.ToImageListQuery()
    if err != nil {
        return "", err
    }
    query, err := url.ParseQuery(strings.TrimPrefix(base, "?"))
    if err != nil {
        return "", err
    }
    if opts.Protected != nil {
        query.Set("protected", strconv.FormatBool(*opts.Protected))
    }
    return "?" + query.Encode(), nil
}
```

Pass this builder to `images.List`, with a pointer to the desired bool.
Only exact lowercase `true` and `false` are accepted on the wire. Empty,
uppercase, whitespace-padded, numeric, and comparison-prefixed values
return `400`, such as `Invalid value 'TRUE' for 'protected' filter. Valid
values are 'true' or 'false'.` for `TRUE`.

Only the last repeated protected value is validated and selected. An
invalid earlier value followed by a valid value succeeds; an invalid
final value fails. The `first` and `next` links retain that final value
exactly once. The filter changes neither image visibility nor the
[protection deletion guard](#protect-an-image-from-deletion).

### Filter by visibility and membership

Set `images.ListOpts.Visibility` to `public`, `community`, `shared`, or
`private` to list only images with that visibility, or send
`visibility=all` to drop the default exclusion of other projects'
`community` images. `private` lists only the project's own private
images. Set `images.ListOpts.MemberStatus` to `pending`, `accepted`,
`rejected`, or `all` to choose which memberships include another
project's `shared` images. The default is `accepted`. The project's own
images are listed whatever their memberships. Other values of either
parameter return `400`. See the [Glance list query validation] and the
[Glance visibility list query].

### Hide an image from the default list

Set `images.CreateOpts.Hidden` to a pointer to `true`, or use
`images.ReplaceImageHidden{NewHidden: hidden}` in
`images.UpdateOpts`, to set `os_hidden` on an owned image. The update
sends one JSON Patch `replace` for `/os_hidden`. The value must be a JSON
boolean and defaults to `false`. `images.UpdateImageProperty` sends its
value as a string, so a `replace` of `os_hidden` through it returns
`400`. Detail, list, and the image schema include `os_hidden`. Only the
owner changes it, as described in [Image visibility across
projects](#image-visibility-across-projects). See the [Glance image
schema properties] and [Gophercloud image hidden update].

The image list leaves out hidden images by default. Set
`images.ListOpts.Hidden` to `true` to send `os_hidden=true` and list only
hidden images. A raw `os_hidden=false` lists only images that are not
hidden, as the default does. The value is case-insensitive. Any other
value returns `400` with `Invalid value '<value>' for 'os_hidden' filter.
Valid values are 'true' or 'false'.`, where `<value>` is lowercased. The
filter combines with the visibility and other filters. Detail, download,
and member requests by ID still work for hidden images. See the [Glance
hidden list filter] and [Glance hidden list query].

Glance added `os_hidden` in Image API v2.7, which the SandStack version
document lists; see the [API version](image-import.md#api-version)
section. Gophercloud v2.15.0 sends and reads `os_hidden` without version
negotiation. See the [Glance hidden image parameters].

The hidden image behavior follows `openstack/glance` commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`.


### Page through the image list

Set `Limit` and `Marker` in `images.ListOpts` and use the SDK pager to
follow `next`. The default limit is 25 and the maximum is 1,000. A raw
`limit=0` returns an empty array. By default, pages list newer images first and use
descending ID order to break timestamp ties. A full page contains a
`next` link, so on a fresh sandbox `Limit: 1` returns the fixture and
links to an empty page. The
marker must identify an image visible to the project even when current
filters exclude it. An unknown or empty marker returns `400`. See the
[Glance image pagination] and [Glance marker lookup].

The `first` link omits the marker. Both links retain the other parameters,
and `next` appends the marker last. SandStack emits `next` relative to the Image
catalog endpoint, as expected by Gophercloud v2.15.0. See the [Glance image
list serializer] and [Gophercloud image next links].

Use [`sort_key=created_at&sort_dir=asc`](image-oldest.md) to select older
images first, including an oldest queued, unprotected, owned cleanup candidate.
Use [name ordering](image-name-sort.md) to select ordinary named candidates
with creation-time and ID ties in the same direction.
The [single-expression syntax](image-name-sort.md#use-a-single-sort-expression)
accepts the same name and creation-time orders through `images.ListOpts.Sort`.

### Fail the next image list request

See [Project-scoped image list failures](image-list-fault.md) to inject one
`503` and verify an explicit client retry without changing image state.

## Share an image with another project

See [Image members in the Glance sandbox](image-members.md).

## Version prefixes, unserved methods, and the image cache

As Glance does before authentication, SandStack reads the first segment after
`/image/`. `v2`, `v2.0` to `v2.7`, `v2.9`, `v2.15` and `v2.17` select the v2
API, `versions` returns the version document with `200`, and any other segment
returns it with `300`. The document itself lists the
[served versions](image-import.md#api-version) only. See the
[Glance version negotiation].

An `Accept` header that starts with `application/vnd.openstack.images-` takes
precedence over the path. `application/vnd.openstack.images-v2.17` with
`/image/images` selects the v2 API. The media type does not remove a version
segment, so it turns `/image/v2/images` into an unknown path that returns
`404`. An unknown version, a second media type, or a quality other than `1`
returns the version document with `300`.

`OPTIONS` on any path under `/image`, with or without a token, returns an empty
`200` without `Content-Type`, `Allow`, or a request ID, as Glance's CORS filter
replaces every answer outside `2xx`. `/image/versions` returns the version
document. No CORS origin is configured, so no `Access-Control` header is sent.
See the [Glance pipeline] and the [CORS middleware].

Every other method that an operation does not serve, including `HEAD`,
`TRACE` and unknown methods, returns `405` with Glance's `Allow` value. Routes
that Glance declares without a body return `400` with
`A body is not expected with this request.` when one is sent.

The cache API answers as Glance does without an image cache directory. Each
call checks its administrator rule, returning `403` with
`You are not authorized to complete <rule> action.`, and then returns `404` with
`Caching via API is not supported at this site.` `PUT` of a missing image
returns `404` with `Image <id> not found.`, and `DELETE` of one returns `500`.
Glance's `/v2/cache/{image_id}` route is matched before `/v2/cache/clean` and
`/v2/cache/prune`, so those paths are read as image IDs and `POST` to them
returns `405`. See the [Glance cache controller] and the [Glance v2 router].

[Glance pipeline]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/etc/glance-api-paste.ini#L37-L44
[CORS middleware]: https://github.com/openstack/oslo.middleware/blob/a3f6844dc10d265bdd9643ffed59c0ef437ce887/oslo_middleware/cors.py
[Glance version negotiation]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/middleware/version_negotiation.py#L41-L75
[Glance cache controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/cached_images.py#L77-L251
[Glance v2 router]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/router.py

## Metadata definition namespaces

See [Metadata definition namespaces](image-metadefs.md).

## Discover image schemas

Follow the `schema` link in an image detail or list response using the
same project token. An image links to `/v2/schemas/image`, served at
`GET /image/v2/schemas/image`. The list links to `/v2/schemas/images`,
served at `GET /image/v2/schemas/images`. Both return `200` with a
Glance JSON schema document. The item schema holds Glance's base image
properties and the optional properties of its default `schema-image.json`,
such as `os_distro`, which carry `is_base: false`. The `disk_format` and
`container_format` enums list `null` followed by the default Glance
[image formats](image-data.md#image-formats) in configuration order. The
collection schema describes the `images` array and its item schema.
`/v2/schemas/member` and `/v2/schemas/members` describe image members.
See the [Glance image schema reference], [Glance collection schema reference],
[Glance schema builders], and [Glance optional image properties].

With Gophercloud v2.15.0, append the returned path without its leading
`/` to `ServiceClient.Endpoint` and fetch the resulting URL with
`ServiceClient.Get`.
Decode the response into a JSON object. The SDK exposes the detail link
as `Image.Schema` and the list link is in the raw response envelope.
See the [Gophercloud image result].

## Change the fixture image

`fixture-image` belongs to the `admin` project, as an image that DevStack
uploads does. The primary project reads it and boots from it, and a change
with its token returns `403`. Use an [administrator
token](identity.md#administrator-tokens), or have the administrator hand the
image over with a `replace` operation for `/owner`. An image that the primary
project creates itself needs neither.

## Rename an image

Use `PATCH /image/v2/images/{image_id}` with the owning project's token.
Send `Content-Type: application/openstack-images-v2.1-json-patch`
and a patch array with a `replace` operation for `/name`. One array can hold
several operations, as [patch operations](image-properties.md#patch-operations)
describe. The `value`
must be a string of at most 255 characters. An unsupported media type
returns `415` with `Accept-Patch` advertising the supported type. See the
[Glance update reference] and [Glance patch media-type handling].

Gophercloud v2.15.0 sets the media type when you call `images.Update`.

```go
image, err := images.Update(ctx, client, imageID, images.UpdateOpts{
    images.ReplaceImageName{NewName: "renamed-image"},
}).Extract()
```

The response is `200` with the full image representation. Subsequent
`images.Get` and `images.List` show the new name. The image ID, activation
status, and file data stay the same. See the [Glance update serializer]
and [Gophercloud image update].

## Replace image tags

Use the same image PATCH request with a `replace` operation for `/tags`.
With Gophercloud v2.15.0, pass `images.ReplaceImageTags{NewTags: tags}`
in `images.UpdateOpts`. Supply `[]string{}` to clear
all tags. A nil slice sends JSON `null` and returns `400`. See the
[Gophercloud image tag replacement].

Each tag is a string of at most 255 characters. SandStack limits the input
array to 128 entries before removing duplicates. Exceeding the limit
returns `413`. The returned tags are distinct and their order is
unspecified. See the [Glance tag schema] and [Glance image tag quota].

## Add or remove one image tag

Use `PUT /image/v2/images/{image_id}/tags/{tag}` to add one tag and
`DELETE` on the same path to remove it. Both return `204` with an empty
body. Adding a tag the image already has succeeds without a duplicate.
Gophercloud v2.15.0 has no image tag package, so send the requests with
`ServiceClient.Put` and `ServiceClient.Delete` on
`client.ServiceURL("images", id, "tags", url.PathEscape(tag))` and
`OkCodes: []int{204}`. Glance saves the image on every successful
request, so `updated_at` changes even when an added tag already exists.
See the [Glance image tag controller] and [Glance image tag routes].

Only a `member` of the owner project or an `admin` token may change tags.
The errors match Glance with the default policies and `enforce_new_defaults` enabled, in the [error format](#error-responses):

| Condition | Status | Message |
| --- | --- | --- |
| `PUT` tag longer than 255 characters | `400` | `Provided object does not match schema 'image': <reason>` |
| Unknown image, or one the project cannot see | `404` | `Image <id> not found.` |
| Visible image of another project | `403` | `You are not authorized to complete modify_image action.` |
| `DELETE` of a tag the image does not have | `404` | `The resource could not be found.` |
| `PUT` of a new tag on an image with 128 tags | `413` | `Image tag limit exceeded for image <id>: The limit has been exceeded on the number of allowed image tags. Attempted: 129, Maximum: 128:` |

The length check runs before the image lookup, as the Glance request
deserializer validates the tag against the image schema. `<reason>` is the
jsonschema `maxLength` error text: the tag's Python representation
followed by `is too long`, the failing schema, and the tag again, wrapped
as `pprint` does at 72 columns. It follows jsonschema 4.26.0, the version
in the OpenStack upper constraints when this was implemented. The
ownership check runs before the quota and absent-tag checks. The quota is
the `image_tag_quota` default of 128 and the trailing colon is part of
the Glance message. The absent-tag `404` is the default `webob` text
because Glance raises it without an explanation. See the [Glance image tag
schema validation], [Glance image tag quota check], [Glance modify image
policy], [Glance tag quota option], and [jsonschema error format].

These endpoints follow `openstack/glance` commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, the latest commit when they
were implemented.

## Download the fixture image

See [Download the fixture image](image-data.md#download-the-fixture-image).

## Download one byte range

See [Download one byte range](image-data.md#download-one-byte-range).

## Deactivate and reactivate images

The owner project can deactivate and reactivate an image through the Glance
actions. See [Deactivate and reactivate Glance images](image-deactivate.md).
SandStack also has a control for any image with data; see
[Deactivate and reactivate an image](image-data.md#deactivate-and-reactivate-an-image).

## Read image locations

`GET /v2/images/{image_id}/locations` returns the stored locations of an
image as a JSON array of `url` and `metadata` objects. The rule
`fetch_image_location` allows `service` and `admin` tokens; see
[Image policy](image-policy.md#rules). An image the project cannot see
returns `404` with `No image found with ID {image_id}`.

SandStack models the Glance single filesystem store with its default data
directory. An `active` or `deactivated` image has one location,
`file:///var/lib/glance/images/{image_id}`, with empty `metadata`; an image
without data returns `[]`. See the [Glance location list] and the
[glance_store filesystem store].

## Fail the next image download

See [Fail the next image download](image-data.md#fail-the-next-image-download).

## Fail the next image metadata read

Send `PUT` to `/_sandstack/image/images/{image_id}/unavailable-detail`
with `X-SandStack-Admin-Token`. The control returns `204` and schedules
one failure for that existing image. The next authorized
`GET /image/v2/images/{image_id}` returns `503` with the explanation
`Image metadata is temporarily unavailable.` in the [error format](#error-responses).
The response has `Cache-Control: no-store`, with no `Retry-After` header. This injected
response is part of the SandStack control.

Retry `images.Get` through the same Gophercloud client to read the original
metadata. Arming and consuming the failure leave the image's status,
timestamps, properties, and data unchanged. Repeating `PUT` keeps one
failure scheduled. Send `DELETE` to the same control URL to cancel it.
Both methods return `404` for an unknown or deleted image and `401` for a
missing or invalid administrator token.

Authentication, project scope, and image visibility are checked before
the pending failure is consumed. A project that cannot see a private image
gets `404` and leaves its failure pending. A permitted reader of a public,
community, or shared image can consume the failure, including a project
other than the owner. Deactivation still permits metadata reads, so it also
permits this failure to be consumed.

Image lists, downloads, updates, and Nova and Cinder's internal image
lookups leave the metadata failure pending. The [Compute image
proxy](compute-image-proxy.md) forwards a client's read and consumes it. The download control is
independent: a download can consume its own failure while metadata remains
scheduled. Deleting an image or [resetting the sandbox](reset.md) clears
its pending metadata failure.

Normal metadata visibility follows Glance
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified as the latest upstream
commit when this control was added. See [Glance metadata show controller]
and [Glance image visibility].

## Error responses

Image API errors follow WebOb's rendering of the exception Glance raises.
The response format follows the `Accept` header:

| `Accept` | `Content-Type` | Body |
| --- | --- | --- |
| `application/json`, as Gophercloud sends | `application/json` | `{"message": "<explanation><br /><br />\n\n\n", "code": "404 Not Found", "title": "Not Found"}` |
| `*/*` or `text/html` | `text/html; charset=UTF-8` | An HTML page with the status and explanation |
| Absent or other | `text/plain; charset=UTF-8` | `404 Not Found`, a blank line, and the explanation |

For example, a detail request for an unknown or invisible image explains
`No image found with ID <image_id>`. Successful `204` responses to upload,
stage, tag, activation, and delete requests carry
`Content-Type: text/html; charset=UTF-8` and an empty body, as WebOb sends
them; the `202` import response does too. A `204` download of a queued
image and a member deletion carry no content type. See the [WebOb
exception rendering].

## Verification

Run `go test ./...` to resolve the Nova image reference and read its
metadata with Gophercloud. See the [Glance discovery reference] and
[Glance image reference].
The list tests exercise exact filters and the live activation state
through Gophercloud and check the HTTP response shape and query errors.
The rename tests follow the new name through detail and filtered list
reads and check media-type negotiation over HTTP.
The tag tests check replacement, clearing, validation, and matching all
requested tags in the image list. The single-tag tests add and remove tags
through Gophercloud and check each status and message over HTTP.
Schema tests resolve the links from detail and list responses and check
the fixture response types against the returned schemas.
The creation tests check the location and queued metadata over HTTP and
read the new record through SDK detail and paginated list requests.
ID filter tests use several images to check exact and multi-ID selection
and preservation of the filter across SDK pages.
Visibility tests check reads, lists, filters, markers, and owner-only
changes for each visibility and membership status in the application,
and the cross-project `403` and `404` cases over HTTP.
Metadata outage tests use Gophercloud for failure and retry, verify that
other operations leave the failure pending, and check the injected
response over HTTP. Application tests cover concurrent consumption,
visibility, cancellation, and deletion/reset cleanup. These checks run
against SandStack; no reference OpenStack deployment was observed for the
metadata outage scenario.
Encoded metadata path tests exercise Gophercloud GET, PATCH, and DELETE,
protection and unprotection, and a pending metadata outage across mutations.
Raw HTTP tests check authentication, project scope, single decoding, PATCH
media types, and canonical response links. Private foreign images remain
hidden; community images are readable across projects but only their owner
can mutate them. These tests run against SandStack with source contracts
checked at Glance `3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`; no
reference OpenStack deployment was run for this scenario.
Hidden image tests check the default exclusion, both filter values, reads
by ID, and owner-only changes in the application and through Gophercloud,
and the filter errors over HTTP.

Wire-format tests check, over HTTP, the `/v2/` links and `Location`
header, second-precision timestamps, the QCOW2 virtual size, the list
link query order and values, the `204` content types, and the error
rendering for each `Accept` case. The conformance scenarios
`image-lifecycle`, `image-update`, `image-tags`, `image-list`,
`image-actions`, and `image-sharing` were compared against a DevStack
reference run on 2026-12-04: DevStack `42fbe375`, Keystone `f6ee80e1`,
Glance `3db7567f` with the file store, an image cache directory, and no
multiple stores, requirements `5f6b132b` (WebOb `1.8.11`, oslo.utils
`10.3.0`), and the default policies. The remaining differences are the
version document, described in the [import API
version](image-import.md#api-version) section. The harness compares
image `tags` as sets, because Glance returns them from an unordered set.
The `image-discovery` scenario adds the discovery endpoints, the gone
Tasks API, and the four schemas. Its remaining differences are the
`web-download` and `copy-image` import methods and the unified-limit
usage that DevStack enables. The allow-list records each of them.
SandStack does not advertise these: `web-download` would fetch an
arbitrary URL from the sandbox, `copy-image` needs multiple stores and the
administrator `copy_image` policy, and unified-limit usage needs quota
enforcement that the sandbox does not implement. The version document
keeps its difference for the same reason, because the cache API versions
need the administrator cache API and v2.17 needs the location API.

Owner-filter tests use Gophercloud and raw HTTP for private, community,
and accepted shared-image visibility, literal values, duplicate last-value
selection, marker access, and owner retention through SDK pages. Lists
leave a metadata failure pending before one failed detail read and an
unchanged retry. Direct application tests separately check public-image
owner selection with a seeded public image; the assembled HTTP fixture is
private, and these tests add no public-creation path. These source-backed
checks follow Glance `3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified
as the latest default-branch commit, and WebOb `1.8.11` at
`ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3` from the [OpenStack dependency
constraints]. They run against SandStack without a reference OpenStack
deployment.

Format-filter tests use Gophercloud with bare/qcow2 images, existing
Cinder-uploaded bare/raw images, and queued records with unset formats.
They check paired selection, existing visibility and owner conditions,
quoted alternatives, last-value parsing, exact operator/quote errors,
null exclusion, SDK pages, and a metadata failure surviving filtered
lists before one failure and a baseline retry. Existing image-ID checks
also exercise the shared operand parser with their original validation
contract. These checks cover ordinary format names and explicit `eq:` or
`in:` operands. They follow the Glance and WebOb revisions recorded for owner
filtering, against SandStack without a reference OpenStack deployment.

Protected-filter tests use a Gophercloud list-options builder to select
cleanup candidates, observe protection changes, and exercise deletion
rejection and successful cleanup through the same client. Raw HTTP checks
strict values, exact errors, last-value validation, existing visibility,
required boolean fields, and relative page queries. Valid and invalid
lists, metadata updates, and a rejected delete leave the metadata failure
pending before one failure and an updated baseline retry. These checks
follow the Glance and WebOb revisions recorded for owner filtering,
against SandStack without a reference OpenStack deployment.

[Glance discovery reference]: https://docs.openstack.org/api-ref/image/versions/index.html
[Glance image reference]: https://docs.openstack.org/api-ref/image/v2/#show-image
[Glance create reference]: https://docs.openstack.org/api-ref/image/v2/#create-image
[Glance delete reference]: https://docs.openstack.org/api-ref/image/v2/#delete-image
[Glance protection tests]: https://github.com/openstack/glance/blob/12.0.0/glance/tests/functional/v2/test_images.py#L553-L575
[Glance protected image error]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/exception.py#L116-L117
[WebOb exception rendering]: https://github.com/Pylons/webob/blob/1.8.11/src/webob/exc.py#L232-L377
[Glance image serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1756-L1771
[Glance image defaults]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L71-L94
[Glance image visibility check]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/utils.py#L44-L74
[Glance image policy enforcement]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/policy.py#L139-L222
[Glance image policy defaults]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/policies/base.py#L36-L74
[Gophercloud image visibility update]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L279-L291
[Glance visibility policies]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/policies/image.py#L94-L116
[Glance capacity requirements]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L222-L246
[Gophercloud image create options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L145-L218
[Gophercloud image delete]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L221-L226
[Gophercloud image protection]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L377-L390
[Glance image schema reference]: https://docs.openstack.org/api-ref/image/v2/#show-image-schema
[Glance collection schema reference]: https://docs.openstack.org/api-ref/image/v2/#show-images-schema
[Glance schema builders]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L2125-L2172
[Gophercloud image result]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/results.go#L81-L90
[Glance image schema properties]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1916-L1920
[Glance hidden list filter]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L528-L534
[Glance hidden list query]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L482-L484
[Glance hidden image parameters]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/api-ref/source/v2/images-parameters.yaml#L603-L611
[Gophercloud image hidden update]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L293-L306
[Glance list reference]: https://docs.openstack.org/api-ref/image/v2/#list-images
[Glance image list serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1871
[Glance list query validation]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1582-L1599
[Glance visibility list query]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L588-L625
[Glance image pagination]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L693-L761
[Glance marker lookup]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L723-L740
[Glance image list filters]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L556-L568
[Glance tag filters]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L513-L519
[Glance ID filters]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L556-L568
[Glance filter operands]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L749-L822
[Gophercloud image list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L25-L78
[Gophercloud image next links]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/urls.go#L42-L64
[Glance update reference]: https://docs.openstack.org/api-ref/image/v2/#update-image
[Glance patch media-type handling]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1507-L1520
[Glance update serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1845-L1853
[Gophercloud image update]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L236-L248
[Gophercloud image tag replacement]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L335-L347
[Glance tag schema]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1981-L1988
[Glance image tag quota]: https://docs.openstack.org/glance/latest/configuration/glance_api.html#DEFAULT.image_tag_quota
[Glance image tag controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_tags.py#L46-L101
[Glance image tag routes]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/router.py#L514-L528
[Glance image tag schema validation]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_tags.py#L104-L112
[Glance image tag quota check]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/quota/__init__.py#L37-L47
[Glance modify image policy]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/policy.py#L176-L196
[Glance tag quota option]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/config.py#L273-L282
[jsonschema error format]: https://github.com/python-jsonschema/jsonschema/blob/v4.26.0/jsonschema/exceptions.py#L99-L126
[Glance metadata show controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L587-L597
[Glance image visibility]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/utils.py#L44-L74
[Glance owner equality]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L556-L575
[Glance owner visibility conditions]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L588-L628
[Glance owner query handling]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1660-L1675
[WebOb repeated parameter lookup]: https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/multidict.py#L94-L98
[OpenStack dependency constraints]: https://github.com/openstack/requirements/blob/9df5a54ec1a9c0dce52031fdf4490b33c6ddd4ab/upper-constraints.txt#L23
[Glance format comparisons]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L556-L568
[Glance format operands]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L749-L822
[Glance protected list filter]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L536-L543
[Glance discovery controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/discovery.py#L47-L311
[Glance optional image properties]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/etc/schema-image.json
[Glance location list]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1484-L1503
[glance_store filesystem store]: https://github.com/openstack/glance_store/blob/b2a68a286e2e52431b7ff89849aadb62e8e57a61/glance_store/_drivers/filesystem.py#L46-L48

[image schema]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L2115-L2390
[create controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L225-L332
[Glance JSON deserializer]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/wsgi.py#L411-L426
[Glance create deserializer]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py
[Glance image minimums]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/domain/__init__.py#L227-L247
[jsonschema error choice]: https://github.com/python-jsonschema/jsonschema/blob/a7277432b0f7bcd0551f6e589d30457017125df4/jsonschema/exceptions.py#L401-L425
