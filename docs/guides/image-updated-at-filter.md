# Poll images by update time

Set Gophercloud v2.15.0 `images.ListOpts.UpdatedAtQuery` to an
`images.ImageDateQuery` with a checkpoint and `images.FilterGTE` to select
visible images updated at or after that checkpoint. Combine it with the
existing owner, status, name or tag selectors and `Limit` for paged polling.
Renaming an older image can make it match the checkpoint without changing
its creation time or the default creation-descending list order.

```go
opts := images.ListOpts{
    Tags: []string{"poll-target"}, Limit: 1,
    UpdatedAtQuery: &images.ImageDateQuery{
        Date: checkpoint, Filter: images.FilterGTE,
    },
}
pages, err := images.List(client, opts).AllPages(ctx)
```

Supported raw `updated_at` values are a timestamp for equality, or a
lowercase `eq:`, `neq:`, `gt:`, `gte:`, `lt:` or `lte:` prefix followed by
a timestamp. Comparisons are inclusive for `gte` and `lte`. A missing
update timestamp matches none of these conditions, including `neq`;
creation time does not substitute for it. Omission leaves time unrestricted.
The filter narrows the existing visible image set and changes no visibility
or lifecycle rules. See [creation-time selection](image-created-at-filter.md) to select boot
images or combine a creation condition with the update condition.

## Dates and precision

The supported form uses a four-digit year, uppercase `T`, hours, minutes
and seconds, and uppercase `Z` or an explicit `+HH:MM`/`-HH:MM` offset.
An optional dot fraction contains one through nine digits. Checkpoints
normalize to UTC and truncate to microseconds, and comparison copies of
stored update timestamps use the same precision. Stored timestamps are
unchanged. Thus `eq:2026-01-02T03:04:05.123456999Z` compares at
`03:04:05.123456Z`. Equivalent offsets select the same images.

Years must remain within `0001` through `9999` after UTC normalization;
offset hours range from `00` through `23` and minutes from `00` through
`59`. Date-only, timezone-free, lowercase-separator, comma-fraction and
wider native ISO8601 forms are outside this initial subset. Whitespace is
not trimmed from operators or dates.

The pinned SDK formats `ImageDateQuery.Date` with RFC3339 at **second
precision**, dropping fractional seconds. Use raw HTTP when checking
fractional boundaries. This SDK serialization is distinct from the
microsecond precision of the filter.

Repeated `updated_at` parameters use the last value. Generated first and
next URLs retain that effective raw value once, including its operator,
fraction and timezone offset. Existing sort and marker behavior applies.
A future lower bound returns an empty list.

An invalid or empty timestamp returns `400` with
`Bad "updated_at" query filter format. Use ISO 8601 DateTime notation.`
A valid timestamp with an unknown operator returns `400` with
`Unable to filter on a unknown operator.` Date validation happens first,
so `unknown:bad` produces the date-format error.

## Independent failures and verification

Polling and metadata updates leave a scheduled
[image detail failure](image.md#fail-the-next-image-metadata-read)
pending. The following detail read fails once, and its retry sees current
metadata. The existing project list-failure control remains independent
of detail failures and update selection.

The baseline is Glance `3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`,
checked against the latest default branch when added. The [SQL date filter]
parses and normalizes dates before applying the [comparison operator].
The [operator splitter] recognizes a whole timestamp as implicit equality.
The [model] permits NULL update times. The [query deserializer] uses the
last repeated value, and the [serializer] builds links from those values.
Parsing precision follows pyiso8601 `2.1.0` at
`c147acc8952bf279a38d5cab1f80be71735a10cf` and its [fraction conversion].

Real Gophercloud requests against SandStack cover second-precision GTE
polling, tagged image pages, a rename entering the result set, unchanged
creation ordering, full metadata and detail503 followed by retry. Raw HTTP
checks cover six operators, implicit equality, nanosecond input truncated
to microseconds, equivalent offsets, foreign-private exclusion, LAST
selection and canonical page links, and exact ordinary errors. Application
tests cover NULL exclusion, comparison boundaries, preserved stored
precision, visibility conjunction and independent list/detail failures.
These source-backed local checks do not include a reference OpenStack
deployment.

[SQL date filter]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L541-L554
[comparison operator]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L825-L852
[operator splitter]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L749-L776
[model]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/models.py#L74-L81
[query deserializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1660-L1675
[serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1869
[fraction conversion]: https://github.com/micktwomey/pyiso8601/blob/c147acc8952bf279a38d5cab1f80be71735a10cf/iso8601/iso8601.py#L135-L149
