# Select a boot image by creation time

Set Gophercloud v2.15.0 `images.ListOpts.CreatedAtQuery` to an
`images.ImageDateQuery` with a checkpoint and `images.FilterGTE` to select
visible images created at or after it. Combine the condition with tags and
`Status: images.ImageStatusActive`, page with `Limit`, then use the chosen
image's ID when creating a Nova server. See
[image-backed boot](compute-servers.md#create-a-server).

Raw `created_at` accepts a timestamp for equality or a lowercase `eq:`,
`neq:`, `gt:`, `gte:`, `lt:` or `lte:` prefix followed by a timestamp.
It uses the same [date grammar and precision](image-updated-at-filter.md#dates-and-precision)
as `updated_at`: explicit-zone RFC3339 with one through nine optional
fractional digits, UTC normalization and microsecond comparisons.
The pinned SDK serializes `ImageDateQuery.Date` at second precision.
Stored timestamps remain unchanged, and default list order remains
creation time descending with the existing ID tie-breaker.

Creation and update conditions combine with AND and the other selectors.
Renaming, annotating or uploading an image can change its update time;
its creation time and creation-filter membership stay unchanged. Native
creation timestamps are nonnullable; a local zero creation sentinel is
excluded rather than substituted with update time.

Repeated `created_at` values use the last one. First and next URLs retain
that effective raw value once, including timezone offsets and fractions.
An invalid or empty date returns `400` with
`Bad "created_at" query filter format. Use ISO 8601 DateTime notation.`
A valid date with an unknown operator returns the shared
`Unable to filter on a unknown operator.` error. Date validation precedes
operator validation. Wider native ISO8601 forms remain outside the grammar
subset linked above.

A selected image's pending
[detail failure](image.md#fail-the-next-image-metadata-read) survives
listing, internal Nova boot lookup and metadata updates. One subsequent
Glance detail request fails; retry sees the latest image metadata.

## Source and verification

The baseline is Glance `3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`,
checked against the latest default branch when added. The [shared date
filter] handles creation and update timestamps identically. The
[creation model] is nonnullable, and the [query conjunction] combines
conditions with AND. Operator parsing, precision and effective query
links follow the [updated-at source contract](image-updated-at-filter.md#independent-failures-and-verification).

Real Gophercloud requests against SandStack select active images across
a second-boundary checkpoint, follow pages, boot Nova from the chosen
image, verify ACTIVE state and its image reference, and rename the image
without changing creation membership. Full metadata and pending Glance
detail503 followed by retry remain covered. Raw HTTP checks cover six
operators, fractional equality, offsets, LAST selection and page links,
foreign-private exclusion, paired creation/update conditions and ordinary
errors. Application tests cover microsecond boundaries, zero sentinels,
mutation stability, visibility and independent detail failures. These
source-backed local checks do not include a reference OpenStack deployment.

[shared date filter]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L541-L554
[creation model]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/models.py#L74-L81
[query conjunction]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L588-L591
