# Filter and sort the image list

`GET /image/v2/images` accepts the filters and sort keys of Glance
`a5e540f5`. Filters narrow what the project can already see.

## Filter by property or attribute

A query key without a dedicated filter selects by the value of that name.
`size`, `virtual_size`, `min_disk` and `min_ram` compare as integers, and an
operand that is not an integer matches nothing. `checksum`, `os_hash_algo`
and `os_hash_value` compare as strings and never match an unset value. Any
other key matches a custom property with exactly that value, so an unknown
key returns an empty list. All filters must match, and a repeated key uses
its last value. A repeated `limit`, `marker` or `member_status` uses the first
value and also matches the last one as a property. A repeated `visibility` must
match both its first and its last value, and an empty one matches nothing.
A repeated `checksum` or `os_hash_value` must also match both.
`deleted` is ignored.

Without a `tag` parameter, each character of `tags` selects a tag.
`deleted_at` matches nothing. `members`, `locations` and `properties` return
`500`, as Glance fails to evaluate them.

`size`, `virtual_size`, `min_disk` and `min_ram` also accept `_min` and
`_max` inclusive bounds. A bound that is not an integer returns `400` with
`Unable to filter on a range with a non-numeric value.`
An integer bound on any other name returns `500`.

A nonempty `changes-since` returns `400` with
`The "changes-since" filter is no longer available on v2.`

With Gophercloud, `images.ListOpts` has no custom property field; send the
query key directly, or filter on the fields it does provide.

## Sort by several keys

The keys are `name`, `status`, `container_format`, `disk_format`, `size`,
`id`, `created_at` and `updated_at`. Use `sort=name:asc,size:desc`, or repeat
`sort_key` and `sort_dir`. In the `sort` form a key without a direction
descends. In the classic form, give no direction, one direction for every
key, or one per key; any other count returns `400` with
`Number of sort dirs does not match the number of sort keys`.

`created_at` and then `id` are appended as tie keys when absent. They follow
the direction when exactly one is given, and otherwise descend. A missing
format or size sorts before any value. Markers compare the same key tuple.

## Check order

A query with a name or value that is not UTF-8, such as `name=%FF`, returns
`400` with `Error decoding your request. Either the URL or the request body
contained characters that could not be decoded by Glance` before any other
check. Glance then checks `visibility`, `changes-since`, `member_status`, `limit`, the sort
keys, `os_hidden` and `protected` before the `get_images` policy. The other
filters are read after it, in the order their names appear, and the marker
comes last. A marker that does not exist returns `400` with
`No image found with ID <marker>`, and one the project cannot see returns `403`
with `Forbidding request, image <marker> not visible`. An administrator can also
name a deleted image.

## Differences from Glance

Names compare by byte order rather than by a database collation.

## Sources

[Query decoding](https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/wsgi.py#L518-L522),
[Parameter checks](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1781-L1922),
[Filter conditions](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L467-L585),
[sort parsing](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1832-L1887),
and [tie keys](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L672-L733).
