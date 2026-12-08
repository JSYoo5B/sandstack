# Filter images by byte size

[Image sandbox](image.md)

Send `GET /image/v2/images?size_min=3&size_max=7` to select images whose
metadata size is between 3 and 7 bytes, inclusive. Either bound can be
omitted. These conditions combine with existing owner, visibility,
membership, format, protection, tag, name, and status filters. See the
[Glance size comparisons].

## Known size and zero bytes

A size of `null` is unknown and never matches a supplied bound. A newly
queued image without uploaded data has an unknown size. An uploaded
zero-byte image has a known size of `0`, and staging data also makes its
size known before import. Omitting both bounds leaves unknown-size images
eligible under the other filters. See [Stage and import an image](image-import.md)
and the [Glance staged size update].

Use raw `size_max=0` to select known zero-byte images. Negative thresholds
are valid: `size_min=-1` includes all otherwise-matching known sizes,
while `size_max=-1` matches none. Valid bounds are independent, so
`size_min=7&size_max=3` returns an empty list rather than a validation
error.

## Gophercloud size options

Gophercloud v2.15.0 exposes `SizeMin` and `SizeMax` as `int64` fields, but
its query encoder omits those fields even when nonzero. Use an explicit
`images.ListOptsBuilder` to send them. See the [SDK size fields] and
[SDK query encoder]. This tested builder retains the other SDK options:

```go
type sizeListOpts struct{ images.ListOpts }

func (opts sizeListOpts) ToImageListQuery() (string, error) {
    base, err := opts.ListOpts.ToImageListQuery()
    if err != nil {
        return "", err
    }
    query, err := url.ParseQuery(strings.TrimPrefix(base, "?"))
    if err != nil {
        return "", err
    }
    if opts.SizeMin != 0 {
        query.Set("size_min", strconv.FormatInt(opts.SizeMin, 10))
    }
    if opts.SizeMax != 0 {
        query.Set("size_max", strconv.FormatInt(opts.SizeMax, 10))
    }
    return "?" + query.Encode(), nil
}
```

Pass this builder to `images.List`, with `SizeMin` or `SizeMax` set in the
embedded options. It omits zero bounds; use a raw zero query or represent
explicit zero with an optional pointer in a custom builder.

## Query conversion and pages

Bounds accept decimal integer text, including signs, leading zeros,
surrounding whitespace, underscores between digits, and Unicode decimal
digits. The decimal repertoire follows CPython 3.14 and Unicode 16,
independently of the Go compiler version. For example, URL-encoded `+003`
is a minimum of 3 and `0_7` is a maximum of 7.

Each repeated bound uses only its last value. An earlier invalid value
followed by a valid value succeeds; a final invalid value fails with
`400` and `Unable to filter on a range with a non-numeric value.`
Explicit empty bounds also fail. See the [Glance range error].

The `first` and `next` links retain each bound's final raw value exactly
once, together with the other supported filters. Marker access is checked
before applying range filters. Page order and relative links follow
[image pagination](image.md#page-through-the-image-list).

## Verification

Gophercloud tests use the explicit builder to send real range queries;
plain `ListOpts` emission is not treated as acceptance. Tests upload short,
long, and empty payloads, stage data, and retain a queued unknown-size
record. SDK and raw HTTP checks cover inclusive, negative, and reversed
bounds, known zero versus null, decimal conversion, last-value errors,
visibility, combined selectors, relative pages, and an uploaded record
joining the next filtered list. Required size and checksum fields are
checked over HTTP. A pending metadata failure survives valid and invalid
lists before one failure and a baseline retry. Other records remain
unchanged.

These source-backed checks use Glance
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified as the latest
default-branch commit, and the WebOb baseline recorded in the
[image owner guide](image.md#filter-images-by-owner). Verification covers
ordinary payload-size bounds; native interpreter limits and database
integer overflow at extreme magnitudes are outside this scenario. The
checks run against SandStack without a reference OpenStack deployment.

[Glance size comparisons]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521-L540
[Glance staged size update]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L407-L427
[SDK size fields]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L59-L63
[SDK query encoder]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/params.go#L410-L455
[Glance range error]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L574-L578
