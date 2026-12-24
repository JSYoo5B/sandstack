# Select images by name alternatives

Use `images.ListOpts.Name` in Gophercloud v2.15.0 to select boot-image
candidates with exact names. Authenticate with the [Identity fixture](identity.md)
and discover the Image v2 client as in the [Image sandbox](image.md).

A plain name or `eq:<name>` selects that exact, case-sensitive name. An
`in:` expression selects any of its operands. For example:

```go
opts := images.ListOpts{
    Name:   `in:"guest, one",guest two`,
    Owner:  projectID,
    Status: images.ImageStatusQueued,
    Limit:  1,
}
pages, err := images.List(client, opts).AllPages(ctx)
```

This selects `guest, one` or `guest two` while also requiring the owner and
status to match. Double quotes keep a comma inside one name; spaces outside
quotes remain literal. For example, `in:missing, guest two` selects a name
with a leading space. Backslashes remain literal rather than being
unescaped. Use explicit equality to select names containing a colon, such
as `eq:eq:literal` for the name `eq:literal`.

The name condition combines with the other supported selectors, including
the [OS annotation filters](image-distro-filter.md). It preserves project
visibility: listing a private name never exposes another project's image.
[Renaming an image](image.md#rename-the-fixture-image) changes subsequent
selection immediately without changing its ID or metadata failure control.
Filtered list reads leave a pending detail failure untouched; the next
metadata GET still returns its scheduled `503`, and an explicit retry
returns the same image state.

## Repeated values, empty names, and pages

Only the last repeated `name` parameter is parsed. An earlier invalid
operand is ignored when followed by a valid final value; an invalid final
value returns `400`. The `first` and `next` links retain the final raw name
expression once, with the other supported selectors. `first` omits the
marker; `next` uses the last returned image's ID as its marker. Follow SDK
pages normally, including when `Limit` is one.

An explicit empty name, `eq:`, or `in:""` matches a stored empty name.
The existing name update accepts `""`, although image creation requires a
nonempty name. A bare `in:` contains no alternatives and matches nothing.
Names remain exact strings; substrings and case folding are not applied.

Unknown comparison operators and malformed quoted operands return `400`
with the shared Glance operand-parser explanation. This scenario covers
ordinary names and explicit `eq:` and `in:` operands. A value that is a whole
ISO 8601 date, such as `2026-12-01T10:00:00Z`, selects that exact name
although it contains colons. The `id`, `status`, and format filters read
values the same way; see the [date exception](https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/utils.py#L746-L773).
Other
list keys retain their documented parsing rules. See [status alternatives](image-status-filter.md)
to select more than one lifecycle status with the same operand syntax.

## Source and verification

The baseline is Glance `3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`,
verified as the latest default-branch commit for this scenario. The
[list query] takes the last scalar value, the [name comparison branch]
applies `eq` or `in`, the [operand parser] defines quote and whitespace
handling, and the [page serializer] retains the final raw scalar query.

Gophercloud tests exercise quoted alternatives, equality, literal spaces,
owner/status/OS-annotation conjunction, paginated selection, private-image
isolation, live renames, and a pending metadata failure. Raw HTTP tests
independently check empty and literal names, repeated-value selection,
canonical page queries, and exact parser errors. Application tests check
name-set matching, renames, marker traversal, and project visibility.
Run `go test ./...` to execute the checks against SandStack. These are
source-backed checks against the assembled local handler; no reference
OpenStack deployment was run for this scenario.

[list query]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521
[name comparison branch]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L556-L568
[operand parser]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L749-L822
[page serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1871
