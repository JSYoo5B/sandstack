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
its last value. `deleted` is ignored.

`size`, `virtual_size`, `min_disk` and `min_ram` also accept `_min` and
`_max` inclusive bounds. A bound that is not an integer returns `400` with
`Unable to filter on a range with a non-numeric value.`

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

## Differences from Glance

`tags`, `members`, `locations`, `properties`, `deleted_at`, and `_min` or
`_max` bounds on other names return `400`. Repeating `id`, `limit`, `marker`,
`visibility`, `os_hidden` or `member_status` also returns `400`. Names compare
by byte order rather than by a database collation.

## Sources

[Filter conditions](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L467-L585),
[sort parsing](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1832-L1887),
and [tie keys](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L672-L733).
