# Select the oldest image cleanup candidate

Use `SortKey: "created_at", SortDir: "asc"` in Gophercloud v2.15.0
`images.ListOpts` to list older images first. For queued, unprotected images
belonging to the requesting project, use the
[protection-filter builder](image.md#filter-protected-images):

```go
unprotected := false
opts := protectedListOpts{
    ListOpts: images.ListOpts{
        Name: "cleanup candidate", Owner: projectID,
        Status: images.ImageStatusQueued,
        SortKey: "created_at", SortDir: "asc", Limit: 1,
    },
    Protected: &unprotected,
}
```

Call `images.List(client, opts).EachPage` and stop after the first callback
to select one candidate. Delete that image with `images.Delete`, then start
a fresh list request to select the next oldest candidate. `AllPages` instead
enumerates every matching image in ascending order.

An explicit owner filter matters for cleanup: a project can see community,
public, or accepted shared images owned by other projects, but it cannot
delete them. Name, status, protection, and owner selectors all apply alongside
the sort. An older protected image or an active image is excluded by these
options.

## Order and markers

Ascending order is `(created_at ASC, id ASC)`. Creation time determines age;
ID order breaks equal-time ties. After a marker, ascending pages select later
creation times, or higher IDs at the same creation time. The marker must name
an image the project can see, even when current filters exclude it. Unknown
or empty markers return `400`, and inaccessible markers return `403`.

The default remains `(created_at DESC, id DESC)`. Explicit
`sort_dir=desc` uses that order too. `sort_dir=asc` can omit the key because
the key defaults to `created_at`; supplying only `sort_key=created_at`
keeps the descending default. The lowercase `asc`/`desc` directions are
supported. Use [name ordering](image-name-sort.md) for the other supported
classic key. The [single-expression syntax](image-name-sort.md#use-a-single-sort-expression)
also accepts `Sort: "created_at:asc"`. Other keys, repeated sort parameters,
and multiple-key expressions remain outside this subset and return `400`.

Classic sort values trim Python-style surrounding whitespace, including
Unicode whitespace and U+001C through U+001F. First/next links retain the
original sort text, so the next request applies the same normalization.
This trimming does not apply to literal annotation filters.

Lists and deletion of another candidate leave a pending
[metadata failure](image.md#fail-the-next-image-metadata-read) untouched.
The [project list failure](image-list-fault.md) applies to valid ascending
requests too, including zero-limit results. Invalid sorts or markers keep
the failure pending.

## Sources and verification

This scenario follows Glance commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified as the latest
default-branch commit when implemented. See
[classic sort parsing](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1603-L1658),
[default tie direction](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L672-L680),
[unique sort keys](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L730-L739),
and [tuple marker comparisons](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L404-L450).

Assembled-server tests use Gophercloud v2.15.0 to select and delete the oldest
eligible owned image, then select the next candidate. They also verify
descending defaults, visibility versus ownership, and independent detail
failures. Raw HTTP checks cover ascending links, raw sort whitespace,
excluded-filter markers, defaults, rejected sort forms, and list-failure
validation order. App tests use equal timestamps and nonmonotonic IDs to
verify both tuple directions and marker ties. These are source-backed checks
against SandStack; no reference Glance deployment was run.
