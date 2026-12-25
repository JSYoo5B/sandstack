# Poll updated hosted servers

Set `servers.ListOpts.ChangesSince` in Gophercloud v2.15.0 to select hosted
`ACTIVE` servers updated at or after a checkpoint. Authenticate with the
[Identity fixture](identity.md) and discover the Compute v2 client as in
the [Compute guide](compute.md).

```go
opts := servers.ListOpts{
    ChangesSince: checkpoint.UTC().Format(time.RFC3339Nano),
    Name: "^poll-server-", Status: "ACTIVE", Limit: 1,
}
pages, err := servers.List(client, opts).AllPages(ctx)
```

The condition is inclusive: `updated_at >= checkpoint`. Stored times are
compared by the whole second, as Nova's database keeps them, so a server
reported at a checkpoint's second matches `changes-since` and
`changes-before` alike. Instance actions and migrations compare the same
way. An item exactly at the checkpoint can appear again on the next poll. Creation time does
not substitute for a missing update timestamp. An omitted condition is
unrestricted, and a valid future checkpoint returns an empty list.

Both `servers.List` and `servers.ListSimple` support the condition with
the existing project, name, status, image and flavor selectors. Detailed
and basic fields remain unchanged. [Pagination](compute-pagination.md)
continues to use creation time descending and UUID ascending; updating an
older server does not make it the newest-created page item. Next links
retain the original checkpoint string, including its timezone offset.

## Checkpoint grammar and precision

Nova accepts every form that `oslo_utils.timeutils.parse_isotime` reads,
and so does SandStack. A four-digit year is required. A missing month or
day is `1`, a missing time is midnight, and a missing offset means UTC, so
`datetime.isoformat()` output such as `2026-01-02T03:04:05` is a valid
checkpoint. `T` or a space separates the date from the time, the `-` and `:`
separators are optional, and a dot or a comma starts the fraction. The
offset is `Z`, `+HH:MM`, `+HHMM`, or `+HH`, and must be shorter than 24
hours. For example, `2026-01-02T03:04:05.123456789Z` and
`2026-01-02T12:04:05.123456789+09:00` represent the same checkpoint.

The parser normalizes to UTC and truncates fractional seconds to
microseconds, as Nova does. Digits beyond the sixth are dropped rather than
rounded, so the examples compare at `03:04:05.123456Z`. A nanosecond
timestamp returned by a server GET is a valid input. Years must be within
`0001` through `9999` after UTC normalization.

An empty or malformed value returns `400`. The ordinary empty error is
`Invalid input for query parameters changes-since. Value: . '' is not a 'date-time'`;
`bad` produces
`Invalid input for query parameters changes-since. Value: bad. 'bad' is not a 'date-time'`.
A lowercase `t` or `z` and a year with an undivided month (`202601`) are
malformed. The last of repeated checkpoints applies. Full schema
diagnostic rendering and extreme calendar/runtime limits are not claimed.

## Live changes and independent reads

Capture a checkpoint, then [rename](compute.md#rename-a-server) an older
matching server while keeping its name within the chosen regex. A fresh
poll selects it when its new update time meets the checkpoint, while
unchanged earlier records remain excluded. Equivalent timezone offsets
produce the same selection.

The filter reads current records, including while a
[retained detail response](compute-faults.md#make-a-detail-read-stale)
still shows the old state. Lists leave a pending
[detail failure](compute-faults.md#fail-the-next-detail-read) intact for
one failed GET and an ordinary retained or current retry.

Use `Status: "ACTIVE"` for this source-backed hosted-instance scenario.
A change query also lists
[deleted servers](compute-pagination.md#deleted-servers). Native
build-request behavior, archived records, cell0 and cross-cell
aggregation or failure behavior are outside these claims. The filter
does not add snapshot pagination across concurrent updates.

## Source and verification

The baseline is Nova `20e4cd8ba54b624cddadc720573483972b8ff528`,
verified as the latest default-branch commit for this scenario. The
[date schema] and [format validator] delegate to [time parsing and UTC
normalization]. The [SQL predicate] compares updated time inclusively,
without a creation fallback. The [controller's deleted-record handling]
lists deleted records with a change filter.

The OpenStack [dependency constraints] at
`9df5a54ec1a9c0dce52031fdf4490b33c6ddd4ab` pin iso8601 2.1.0, whose
release commit is `c147acc8952bf279a38d5cab1f80be71735a10cf`. Its
[fraction conversion] truncates decimal fractions to microseconds.

Gophercloud tests check inclusive checkpoints, paginated projections,
rename-driven membership, equivalent offsets, future empty results,
creation-based ordering, full metadata and an untouched server detail
failure. Raw HTTP tests check microsecond truncation, raw checkpoint
retention through pages, timestamps without an offset, and the exact errors
of malformed forms.
Application tests inject a controlled clock to check inclusive boundaries,
missing timestamps without fallback, conjunctions and live versus
stale/fault reads. Run `go test ./...` to execute these source-backed
checks against SandStack. No reference Nova deployment was run for this
scenario.

[date schema]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/servers.py#L676-L679
[format validator]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/validation/validators.py#L56-L68
[time parsing and UTC normalization]: https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/timeutils.py#L45-L96
[SQL predicate]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/db/main/api.py#L1608-L1631
[controller's deleted-record handling]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L260-L285
[dependency constraints]: https://github.com/openstack/requirements/blob/9df5a54ec1a9c0dce52031fdf4490b33c6ddd4ab/upper-constraints.txt
[fraction conversion]: https://github.com/micktwomey/pyiso8601/blob/c147acc8952bf279a38d5cab1f80be71735a10cf/iso8601/iso8601.py#L135-L149
