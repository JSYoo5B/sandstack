# Select image candidates in name order

Use classic `SortKey: "name"` with `SortDir: "asc"` or `"desc"` in
Gophercloud v2.15.0 `images.ListOpts` to enumerate matching images by name.
Authenticate with the [Identity fixture](identity.md) and discover the
Image v2 client as in the [Image sandbox](image.md).

```go
opts := images.ListOpts{
    Owner: projectID,
    Name: "in:alpha,bravo,delta,zulu",
    Status: images.ImageStatusQueued,
    SortKey: "name", SortDir: "asc", Limit: 1,
}
pages, err := images.List(client, opts).AllPages(ctx)
```

`AllPages` returns every match in order. Use `EachPage` and return `false`
from the first callback to select just the first candidate. Name, owner,
status, and the other supported filters still apply; sorting grants no
additional visibility or mutation permission.

Ascending order is `(name ASC, created_at ASC, id ASC)`. Descending order
reverses all three fields. Creation time breaks equal-name ties, then ID
breaks equal-name/equal-time ties. A name key without a direction defaults
to descending. A direction without a key still uses the default
`created_at` key as in [oldest-first selection](image-oldest.md).

Markers use the same strict tuple comparison as sorting. A marker must
name an image the project can see, even if current filters exclude it.
For example, with names `alpha`, `bravo`, and `zulu` selected, a visible
`delta` marker leaves only `zulu` in ascending pages. First/next links
retain the original sort text, including the existing Python-style
surrounding whitespace handling.

[Rename an image](image.md#rename-the-fixture-image), then issue a fresh
list to observe its new position. Sorting and renaming leave a pending
[metadata failure](image.md#fail-the-next-image-metadata-read) intact;
one detail request fails with `503`, and an explicit retry returns the
renamed image. Other images keep their metadata. This does not provide
snapshot pagination across concurrent name changes.

## Use a single sort expression

Set `images.ListOpts.Sort` to `"name:asc"`, `"name:desc"`,
`"created_at:asc"`, or `"created_at:desc"` instead of the classic fields.
It uses the same ordering, ties, filters and marker comparisons. A key
without a direction, such as `"name"`, or an empty direction after the
colon, such as `"name:"`, defaults to descending. The whole expression
and its key and direction trim Python-style surrounding whitespace;
page links retain the raw expression.

Use either `Sort` or the classic fields in one request. The presence of
`sort` alongside `sort_key` or `sort_dir`, even with an empty classic
value, returns `400` with the explanation
`Old and new sorting syntax cannot be combined`. Empty expressions,
unknown keys or directions, repeated `sort` parameters and multiple
comma-separated keys return `400` in the supported subset. These
rejections leave a pending [list failure](image-list-fault.md) intact.
A subsequent valid request, including `limit=0`, consumes that failure.

## Supported boundary and verification

The classic keys are `created_at` and `name`, with lowercase `asc` and
`desc` directions. Repeated sort keys or directions and multiple keys
remain unsupported and return `400` in either syntax.
SandStack compares its nonnull name strings deterministically by byte
order. The source-backed scenarios exercise ordinary lowercase ASCII
names. SQL backend-specific collation for case, Unicode, punctuation or
trailing spaces, and native NULL-name ordering are outside these claims.

The baseline is Glance `3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`,
verified as the latest default-branch commit for this scenario. See
[classic key and direction parsing], [default tie direction], [appended
unique keys], and [tuple marker comparisons]. Native query ordering is
delegated to its configured database, which is why this scenario does not
claim every database collation.

Gophercloud tests check paginated ascending and descending names,
equal-name creation-time ties, default key/direction behavior, stopping at
the first page, renaming, and a pending detail failure with full metadata
preservation. Raw HTTP tests check raw page queries, strict visible-marker
tuples, defaults and inaccessible markers. Application tests use a
controlled clock and nonmonotonic IDs to check equal-time ties and full
one-item traversal in both directions. Run `go test ./...` to execute these
checks against SandStack. No reference Glance deployment or database
collation comparison was run for this scenario.

Single-expression SDK tests independently check both keys and directions,
descending defaults, paginated markers, renaming and a pending detail
failure with full metadata preservation. Raw HTTP tests also check raw
expression retention, syntax conflicts by key presence, validation before
list-failure consumption and valid zero-limit failure/recovery.

[classic key and direction parsing]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1603-L1658
[default tie direction]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L672-L680
[appended unique keys]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L730-L739
[tuple marker comparisons]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L404-L450
