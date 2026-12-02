# Select servers by their current flavor

Set `servers.ListOpts.Flavor` in Gophercloud v2.15.0 to select servers
using one of the public [fixture flavors](compute.md#read-the-server-flavor).
Authenticate with the [Identity fixture](identity.md) and discover the
Compute v2 client as in the [Compute guide](compute.md).

```go
opts := servers.ListOpts{
    Flavor: "1", Image: imageID,
    Name: "^flavor-choice-", Status: "ACTIVE", Limit: 1,
}
pages, err := servers.List(client, opts).AllPages(ctx)
```

The flavor condition combines with image, name, status and project
conditions. It works with detailed `servers.List`, basic
`servers.ListSimple`, and [marker pagination](compute-pagination.md).
Both projections and the creation-time/UUID page order remain the same.
Next links retain the raw flavor query value.

## Public IDs and syntax validation

Supply public fixture ID `1` or `2`. Nova resolves an accessible flavor
by its public ID, then compares instances using the resolved internal
type. SandStack models that lookup with its immutable public fixtures
and compares the current server flavor ID. No URL/path extraction,
numeric coercion or trimming is applied to the supplied value. Inputs
such as `/flavors/1`, a full URL ending in `/1`, and `01` do not identify
fixture `1`.

Native query validation also checks the value as a nonempty regular
expression. That guard checks syntax; it does not turn flavor selection
into regex matching. A valid expression such as `^1$` or `1|2` is still a
literal public ID lookup and returns an empty list. An unknown ID returns
`200` with `{"servers":[]}` rather than a flavor `404`.

A raw empty value returns `400` with this `badRequest` message:

```text
Invalid input for query parameters flavor. Value: . '' is not a 'regex'
```

The ordinary malformed expression `[` also returns `400`, with
`Invalid input for query parameters flavor. Value: [. '[' is not a 'regex'`.
These checks cover the fixture IDs and ordinary syntax shared by Go and
Python regex engines. Exotic Python-only expressions and full schema
diagnostic rendering are outside this subset. Gophercloud omits an empty
`ListOpts.Flavor`; use raw HTTP to send the empty query explicitly.

Flavor resolution precedes marker lookup. An unknown flavor therefore
returns an empty list even with an unknown marker and `limit=0`. A known
flavor proceeds to the usual marker validation, where an unknown nonempty
marker returns `400`. Invalid limit values still return their ordinary
validation error before application selection.

## Resize membership and scope

[Resize a server](compute-resize.md#resize-a-server) from flavor `1` to `2`.
During `VERIFY_RESIZE`, it uses the new flavor but is excluded by
`status=ACTIVE`. Confirming restores `ACTIVE` eligibility under flavor `2`;
reverting restores the original flavor. Its unchanged creation time
determines its list position, even though its update time changed.

Lists use current flavor state while [retained GET responses](compute-faults.md#make-a-detail-read-stale)
can show an earlier flavor. Both list modes and resize operations leave
a pending [detail failure](compute-faults.md#fail-the-next-detail-read)
on an unaffected server for its next GET, followed by an unchanged retry.

This flow uses the two public fixture flavors at Nova API 2.1. Private or
dynamic flavor catalogs, backend-specific SQL collation and padding, and
native repeated-query semantics are outside its claims. Repeated
`flavor` values return `400` in SandStack's single-value selector subset.

## Source and verification

The baseline is Nova `20e4cd8ba54b624cddadc720573483972b8ff528`,
verified as the latest default-branch commit for this scenario. The
[query schema] and [regex validator] define the syntax guard and [query
errors]; the [compute lookup] resolves flavor before instance selection;
[flavor visibility and lookup] define accessible public IDs; and the
[server error mapping] converts an unknown flavor to an empty list.

Gophercloud tests select paginated basic and detailed candidates,
resize and confirm one server, and check changed membership, unchanged
creation order, full metadata and a pending detail failure on another
server. Raw HTTP checks cover structural literal nonmatches, empty and
ordinary invalid syntax, exact error messages, marker precedence and
combined page queries. Application tests exercise project and filter
conjunction, resize/confirm/revert and live versus stale/fault reads.
Run `go test ./...` to execute these source-backed checks against
SandStack. No reference Nova deployment or database collation comparison
was run for this scenario.

[query schema]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/servers.py#L638-L648
[regex validator]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/validation/validators.py#L37-L53
[query errors]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/validation/validators.py#L303-L317
[compute lookup]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3128-L3170
[flavor visibility and lookup]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/objects/flavor.py#L276-L325
[server error mapping]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L345-L367
