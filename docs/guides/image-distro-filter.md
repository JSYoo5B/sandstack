# Select images by distribution and version

Set an image's `os_distro` and `os_version` strings with the
[annotation operations](image-properties.md), then select matching images:

```http
GET /image/v2/images?os_distro=ubuntu&os_version=22.04
```

Both properties must match when both selectors are supplied. Either selector
can be omitted independently. Values match the current stored strings
exactly, including case and whitespace. Replacing or removing an annotation
changes subsequent results.

An explicit empty value selects images with an existing empty value for
that property. Images without the property do not match. Omitting a parameter
leaves its property unrestricted. Text such as `eq:ubuntu` or
`in:22.04,24.04` is literal annotation data, not an operator or a set.
Versions are opaque strings: `22.04`, `022.04`, and `22.4` are different;
there is no numeric or semantic-version interpretation.

## Use a Gophercloud list builder

Gophercloud v2.15.0 `images.ListOpts` has no custom-property field. Supply
a narrow `ListOptsBuilder` instead. This helper uses `net/url` and `strings`:

```go
type imageOSListOpts struct {
    images.ListOpts
    Distro  *string
    Version *string
}

func (opts imageOSListOpts) ToImageListQuery() (string, error) {
    encoded, err := opts.ListOpts.ToImageListQuery()
    if err != nil {
        return "", err
    }
    query, err := url.ParseQuery(strings.TrimPrefix(encoded, "?"))
    if err != nil {
        return "", err
    }
    if opts.Distro != nil {
        query.Set("os_distro", *opts.Distro)
    }
    if opts.Version != nil {
        query.Set("os_version", *opts.Version)
    }
    return "?" + query.Encode(), nil
}
```

Use it with the ordinary pager:

```go
distro, version := "ubuntu", "22.04"
pages, err := images.List(client, imageOSListOpts{
    ListOpts: images.ListOpts{Name: "guest image", Limit: 1},
    Distro:   &distro,
    Version:  &version,
}).AllPages(ctx)
```

A pointer to `""` preserves the explicit empty filter. Other options still
use the existing SDK serialization and supported
[list query subset](image.md#list-and-filter-images).

## Paging, visibility, and faults

The last repeated value of each OS selector determines its filter. Both
`first` and `next` links retain only those final values. Marker validation
and ordering remain unchanged, and both properties must match alongside
name, owner, status, tags, and other supplied selectors.

The annotation does not grant access to an image. Other projects' private
matches stay hidden, and shared images retain the usual membership and
accepted-status requirements. An owner filter still cannot grant access.

Only `os_distro` and `os_version` are supported annotation query keys. Other
annotations can be stored and read, but their query keys remain unsupported
and return `400`. This does not add arbitrary property filters, property operators,
or numeric property ranges.

Filtered lists leave a pending
[metadata failure](image.md#fail-the-next-image-metadata-read) untouched.
The [project list failure](image-list-fault.md) is consumed by a valid
filtered request, including an empty result. Malformed queries and missing
or inaccessible markers retain their normal errors and leave it pending.

## Sources and verification

This scenario follows Glance commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified as the latest
default-branch commit when implemented. See
[literal property equality](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521-L585),
[visibility and membership](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L588-L628),
and [scalar link serialization](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1871).
Each [property join](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L715-L717)
uses a distinct alias, so the conditions can match different stored rows
and are combined with AND.
Operator parsing at the cited filter code applies to its listed core fields,
not to these extra-property values.

Assembled-server tests use Gophercloud v2.15.0 for paginated selection,
paired selection and independent omission, live annotation changes, empty
versus missing values, project isolation, and independent metadata failures.
Raw HTTP checks cover literal prefixes, case and whitespace, opaque version
values, duplicate normalization of both keys in links, accepted sharing,
unsupported queries, and validation before a list failure. These are
source-backed checks against SandStack; no reference Glance deployment was run.
