# Select images by lifecycle status alternatives

Use `images.ListOpts.Status` in Gophercloud v2.15.0 to select images before
and after an upload. Authenticate with the [Identity fixture](identity.md)
and discover the Image v2 client as in the [Image sandbox](image.md).

```go
opts := images.ListOpts{
    Status: images.ImageStatus("in:queued,active"),
    Owner:  projectID,
    Limit:  1,
}
pages, err := images.List(client, opts).AllPages(ctx)
```

A plain value or `eq:<status>` matches exactly. An `in:` expression matches
any of its operands; the quoted expression `in:"queued",active` has the
same result as `in:queued,active`. Spaces and case remain literal, so
`in:queued, active` does not select `active` through its second operand.
Unknown status strings return an empty result rather than a validation
error. Empty equality operands and a bare `in:` also match nothing.

Combine status selection with [name alternatives](image-name-filter.md),
owner, [OS annotations](image-distro-filter.md), or the other supported
selectors. Alternatives within the status condition are OR; separate
conditions must all match. Project visibility still applies. A list with
no supplied status condition includes all otherwise eligible statuses.

[Create and upload](image-data.md#upload-a-queued-image-file) an image with
the supported formats to observe it move from `queued` to `active`.
Subsequent list requests reflect that change. The fixture's existing
[deactivation control](image-data.md#deactivate-and-reactivate-the-fixture-image)
likewise moves it between `active` and `deactivated` selection. A deleted
image stays absent even when `deleted` or `pending_delete` is among the
requested operands. Accepting a status operand does not add a new
lifecycle state, soft-delete workflow, or direct status update operation.

Only the last repeated `status` parameter is parsed. An invalid earlier
expression is ignored when the final value is valid; an invalid final
operator or malformed quoted expression returns `400`. Page links retain
the final raw expression once. `first` omits the marker, and `next` retains
the filters and limit with the last returned image's marker. SDK pagination
works with mixed status sets and `Limit: 1`.

Image list requests and successful uploads leave a pending
[metadata failure](image.md#fail-the-next-image-metadata-read) intact. The
next detail request still returns its one scheduled `503`; an explicit
retry returns the image's current uploaded state.

## Source and verification

The baseline is Glance `3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`,
verified as the latest default-branch commit for this scenario. The
[database list query] takes the last scalar value, applies the shared
status `eq`/`in` branch, and filters out deleted and killed images. The
[list controller] forces the normal deleted exclusion. The [operand
parser] defines exact values, quoted operands and errors, and the [page
serializer] retains the final raw scalar value. This scenario supports
ordinary status strings and explicit `eq:` or `in:` operands; native
Glance's implicit ISO8601 operand exception remains outside the subset.

Gophercloud tests check mixed-status pagination, name/owner conjunction,
unknown operands, queued-to-active upload, full current metadata, and a
pending detail failure across those operations. Raw HTTP tests check
exact statuses, literal and empty operands, last-value parsing, query
canonicalization, operator errors, deactivation, reactivation and deletion.
Application tests check status sets, upload transitions and combined
conditions. Run `go test ./...` to execute these source-backed checks
against SandStack. No reference OpenStack deployment was run for this
scenario.

[database list query]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L505-L568
[list controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L518-L528
[operand parser]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L749-L822
[page serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1871
