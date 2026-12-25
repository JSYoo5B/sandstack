# Neutron resource tags

Use the [Networking sandbox](network.md) to authenticate. SandStack
implements Neutron resource tag operations for the networks,
subnets, subnet pools, ports, routers, security groups, floating IPs,
trunks, and QoS policies that it models. See the [Neutron tag controller] and [Neutron tag plugin] for the
operation sources. Additive bulk requests retain existing tags; see
[Neutron additive tag requests] and [Neutron additive tag storage].
Port creation tags follow Neutron
`ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f` and neutron-lib
`e80ebb3510605e7f703abffad23f2b7a8d0a9c1b`.

## Manage tags on a resource

Replace `{resources}` with `networks`, `subnets`, `subnetpools`, `ports`, `routers`,
`security-groups`, `floatingips`, `trunks`, or `qos/policies`. In Gophercloud v2.15.0, pass the
same collection name as the `resourceType` argument to the
[Gophercloud attributestags] functions. QoS policy tags are also served under
`policies`, the path that openstacksdk uses, as described under
[other spellings of a path](network.md#other-spellings-of-a-path).

| Request | Gophercloud | Behavior |
| --- | --- | --- |
| `GET /network/v2.0/{resources}/{id}/tags` | `attributestags.List` | Returns `200` with `{"tags":[...]}`. |
| `POST /network/v2.0/{resources}/{id}/tags` | `ServiceClient.Post` | Adds the `tags` list while retaining existing tags. Returns `200` and echoes the request body, the [status Neutron assigns](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/resource.py#L112-L121) to an action its tag extension does not list. |
| `PUT /network/v2.0/{resources}/{id}/tags` | `attributestags.ReplaceAll` | Replaces every tag with the `tags` list in the body. Returns `200` and echoes the request body. |
| `DELETE /network/v2.0/{resources}/{id}/tags` | `attributestags.DeleteAll` | Removes every tag. Returns `204`. |
| `GET /network/v2.0/{resources}/{id}/tags/{tag}` | `attributestags.Confirm` | Returns `204` when the tag is present, or `404 TagNotFound`. |
| `PUT /network/v2.0/{resources}/{id}/tags/{tag}` | `attributestags.Add` | Adds one tag. Returns `201` with the JSON body `null`. Adding a tag that is already present also returns `201`. |
| `DELETE /network/v2.0/{resources}/{id}/tags/{tag}` | `attributestags.Delete` | Removes one tag. Returns `204`, or `404 TagNotFound` when the tag is absent. |

`attributestags.Confirm` reports `false` for the `404` response. Show and
list responses for each resource include a `tags` array, which is `[]`
for an untagged resource. Neutron does not define an order for these
arrays. SandStack returns tags in ascending order. The tag endpoints ignore
query parameters, including `fields`, and the `DELETE` requests ignore a JSON
request body.

Each operation decodes its parent resource ID URL segment once. An
equivalent encoded UUID addresses the same resource. A double-encoded ID
retains its literal percent sequence and follows the
[unknown-resource behavior](#access-and-unknown-resources) below.
The tag URL segment is also decoded once: a tag named `percent%2F` uses
`percent%252F` in the URL and differs from `percent/`. Plus signs stay
literal, and JSON tag strings are not URI decoded. See [URI equivalence]
and [URI decoding].

Changing the stored tag set updates the parent resource's `revision_number`
and `updated_at` on every supported collection. A successful request that
keeps the same set preserves both fields, even if it submits tags in a
different order.

## Discover additive tag creation

Call `extensions.Get(ctx, client, "tag-creation").Extract()` in Gophercloud
v2.15.0 or send `GET /network/v2.0/extensions/tag-creation`. The
[advertised descriptor](network-extensions.md#list-extensions) identifies
additive `POST /{resources}/{id}/tags` on an existing resource. See the
[Neutron tag creation descriptor] and [Neutron additive tag requests].

Use the same [write permissions](#access-and-unknown-resources) as for
other tag mutations.

Gophercloud v2.15.0 has no bulk-add helper. Send the request through its
service client and read the resulting set with `attributestags.List`.

```go
body := map[string]any{"tags": []string{"blue", "green"}}
var response map[string]any
_, err := client.Post(ctx, client.ServiceURL("networks", networkID, "tags"),
    body, &response, &gophercloud.RequestOpts{OkCodes: []int{200}})
```

Repeated bulk additions are idempotent. An empty list leaves existing tags
in place. The response echoes the supplied list, while subsequent resource
and tag reads expose the complete stored set. Each request may contain up to
50 distinct tags. The stored set can grow beyond 50 across requests. See
[Neutron additive tag storage].

## Create a port with tags

Include `tags` in a port creation request to store its initial tags in the
same operation as the port and its address. Omit the field or send `[]` to
create an untagged port. Gophercloud v2.15.0 accepts an extended options
builder for this field.

```go
type TaggedPortCreateOpts struct {
    ports.CreateOpts
    Tags []string `json:"tags"`
}

func (opts TaggedPortCreateOpts) ToPortCreateMap() (map[string]any, error) {
    return gophercloud.BuildRequestBody(opts, "port")
}

created, err := ports.Create(ctx, client, TaggedPortCreateOpts{
    CreateOpts: ports.CreateOpts{NetworkID: networkID},
    Tags: []string{"frontend", "web"},
}).Extract()
```

Initial tags use the same unique-string and 255-character validation as the
tag endpoints. Creation accepts more than 50 tags because the ML2 extension
driver adds them directly within the port transaction. Invalid tags return
`400 HTTPBadRequest` with `Invalid input for tags. Reason: <detail>.`, using
the validation details below. A rejected creation allocates no port or
address. Inline port updates reject `tags` with `400`. Use the tag endpoints
to change an existing port's tags.

The `tag-ports-during-bulk-creation` extension reports that each item of a
[bulk port creation](network.md#create-several-resources-in-one-request)
accepts the same field. A rejected item creates none of the ports. See
[Neutron port tag attribute],
[Neutron port tag creation], and [Neutron attribute validation].

## Tag values

A tag is any JSON string of at most 255 characters. The empty string and
strings containing commas are valid tags. A comma-containing tag cannot be
matched by a list filter, because the filters split values on commas.
Replacement and bulk-add requests accept at most 50 distinct tags each.
Single-tag additions check the resulting total against 50. A bulk-add
request checks only its supplied list, so multiple valid requests can leave
more than 50 stored tags. Individual deletion and clearing still work on
that set. See [Neutron additive tag requests], [Neutron additive tag storage],
the [Neutron tag limits], and [neutron-lib string validators].

A missing replacement or bulk-add body returns `500`, because the
[tag methods](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L227-L268) cannot run without one, and a body that is not JSON returns
`400 MalformedRequestBody`.
Otherwise the body must be an object with a `tags` list. Each failure
below returns `400 InvalidInput` with the message
`Invalid input for operation: <detail>.`:

| Request | Detail |
| --- | --- |
| A non-object body, or a body without `tags` | `Invalid tags body` |
| A `tags` value that is not a list | `'<value>' is not a list` |
| A repeated tag | `Duplicate items in the list: '<tag>, <tag>'` |
| A list item that is not a string | `'<value>' is not a valid string` |
| A tag longer than 255 characters | `'<tag>' exceeds maximum length of 255` |

Neutron formats non-string values in Python notation, such as `None`,
`False`, `1.0`, or `['red']`. The duplicate check runs before the string
check. Single-tag requests check only the path tag's length. More than 50
distinct tags in a replacement or bulk-add request, or in the resulting set
for a single-tag addition, returns `400 BadRequest`
with `Bad <collection> request: The number of tags exceed the per-resource
limit of 50.`. The collection name uses underscores, such as
`security_groups`.

## Access and unknown resources

### Read tags

Listing tags and confirming one tag on a private resource owned by the
token's project require effective `reader` or `admin`. A `member` or
`manager` qualifies through the [Identity role implication] to `reader`.
The legacy `advsvc` role also qualifies for network and port tag reads. A token with only `service` or only an unrelated custom role
receives `403 PolicyNotAuthorized` on these private resources. The
message is `rule:get_<resource>:tags is disallowed by policy`, where
`<resource>` is a singular name such as `security_group`. See the
[network read policy], [subnet read policy], [port read policy],
[router read policy], [security group read policy], and [floating IP read policy].

Another project's private resource answers the same `403`, for reads and
writes: Neutron [looks it up with an elevated context][tag lookup] and then
applies the tag policy.

A domain-scoped or system-scoped token, including an administrator's,
receives `403 InvalidScope` for the tags of any network or subnet, because the
rules accept only [project scope]. For a caller's project, networks shared with
that project, their subnets, and security groups shared with the project
support tag reads regardless of role. External networks and their subnets get
no such exception: the object Neutron [looks up for the tag policy][tag lookup]
has no `router:external` field, so the rule that shows an external network and
its `tags` attribute does not open its tag routes. Another project's external
network answers `403` unless the network is also shared with the caller.
An `advsvc` token also reads the tags of every network and port, and writes
those of every port. An `admin` token reads the tags of any project's
resource, as the policy's admin rule allows. See the [Neutron tag reads] and [oslo.policy error].

Confirming one tag validates the path tag's length before parent lookup
and authorization. For a visible parent, the role check precedes the
`404 TagNotFound` response for a missing tag. A denied confirm request
returns `403` even when the tag is absent. Reads preserve the tag set,
revision, and update timestamp.

### Write tags

Additive `POST`, both `PUT` routes, and both `DELETE` routes require a token
scoped to the owning project with effective `member` or `admin`, apart from
the cases below. A `manager`
qualifies through the [Identity role implication] to `member`. The legacy
`advsvc` role also qualifies for ports of every project. The ownership
requirement covers resources on shared networks. An `admin` token writes the
tags of any project's resource. An unscoped token gets the policy's `403`,
or `500` for a missing resource; domain and system tokens receive `403`. See the [network], [subnet], [port],
[router], [security group], and [floating IP] tag creation policies, the
[Neutron tag update and delete actions], and the [Neutron port tag delete policy].

A token with only `reader` or only `service` receives `403 PolicyNotAuthorized`
even if the request adds only existing tags, supplies an empty list, clears
an empty tag set, or tries to delete a missing tag. The message is
`rule:<action>_<resource>:tags is disallowed by policy`, with `create` for
`POST`, `update` for either `PUT`, and `delete` for either `DELETE`. The
resource name is singular, for example `security_group`. A denial preserves
tags, revision, and update timestamp.

For valid project-scoped tokens, body and path validation precede the parent
lookup. An invalid request can therefore return `400` before the parent
lookup or role check. On a known parent, the authorization check precedes
the tag-count limit and the `TagNotFound` check. A reader sending 51 otherwise
valid tags receives `403`.

At the pinned revision, Neutron's tag controller does not translate an
unknown resource ID into a not-found error. The lookup returns an empty
result, and building the policy action then fails. The API reports
`500 HTTPInternalServerError` with `Request Failed: internal server error
while processing your request.`. SandStack reproduces this response
for unknown IDs on every tag endpoint, before the role check. See
the [Neutron tag resource lookup] and [Neutron exception translation].

### QoS policy tags

QoS policy tag operations follow the same validation, limit, revision, and
unknown-resource behavior. Policy rule names use `policy`, such as
`rule:update_policy:tags`. Reading tags of an own policy requires effective
`reader` or `admin`; a policy [shared](network-qos.md) with the caller's
project is readable regardless of role. Writing requires the owning project
with effective `manager` or `admin`; `member` alone receives
`403 PolicyNotAuthorized`. See the
[QoS policy tag rules](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/qos.py).

## Filter lists by tag

Each supported resource list accepts these filters. A value can hold
several comma-separated tags, and a repeated key adds its tags to the
same set.

| Filter | Matches resources that |
| --- | --- |
| `tags` | have every listed tag. |
| `tags-any` | have at least one listed tag. |
| `not-tags` | do not have every listed tag. |
| `not-tags-any` | have none of the listed tags. |

For example, `?tags-any=red,blue` matches the same resources as
`?tags-any=red&tags-any=blue`. Different filters must all match, and they
combine with the other filters each list supports. An empty value names
the empty tag, so `?tags=` selects resources tagged with `""`. In
Gophercloud v2.15.0, set `Tags`, `TagsAny`, `NotTags`, or `NotTagsAny` in
the resource's `ListOpts`. Lists still reject unsupported keys, such as
`tag`, with `400`. See the [Neutron tag filters] and [Neutron filter
parsing].

## Omissions

- Inline tags are supported only on single and bulk port creation, as in
  Neutron.
- Neutron also tags network segment ranges, which SandStack does not model.

## Verification

Run `go test ./...`. The application tests cover replacement, addition,
removal, access rules, the tag limit, and the four filters. The
Gophercloud tests exercise additive bulk requests through the service client,
including idempotence, per-request limits, and large stored sets, and every
`attributestags` operation on networks
and ports, the list filters on networks and ports, and tag replacement
and filtering on the other four resources. The HTTP tests check the
status codes, bodies, and validation messages for all six collections,
along with the policy and unknown-resource errors and the filter parsing.
The filter tests follow the [Neutron tempest tag filter cases].
Port creation tests check inline tags through creation, detail, tag reads,
and list filters, along with validation and failed-request allocation state.

Encoded-parent regressions exercise all seven tag operations with
Gophercloud and raw HTTP, including additive requests through the service
client. They compare canonical views across the six supported resource
collections and check literal tag values, authorization, double encoding,
and independent parent-network detail controls. These checks follow
Neutron `0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
upstream commits when added. They run against SandStack without a
reference OpenStack deployment.

[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Neutron tag controller]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/tagging.py#L206-L365
[Neutron tag plugin]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/services/tag/tag_plugin.py#L65-L145
[Gophercloud attributestags]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/attributestags/requests.go
[Neutron tag limits]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/extensions/tagging.py#L50-L125
[neutron-lib string validators]: https://github.com/openstack/neutron-lib/blob/5.0.0/neutron_lib/api/validators/__init__.py#L165-L346
[oslo.policy error]: https://github.com/openstack/oslo.policy/blob/6.0.0/oslo_policy/policy.py#L298-L308
[Neutron tag resource lookup]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/tagging.py#L144-L204
[Neutron exception translation]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/api/api_common.py#L453-L521
[Neutron tag filters]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/objects/tag.py#L30-L103
[Neutron filter parsing]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/api/api_common.py#L77-L118
[Neutron tempest tag filter cases]: https://github.com/openstack/neutron-tempest-plugin/blob/fb16056011dd71d4d0e768e9f61fc7aa2f4317c0/neutron_tempest_plugin/api/admin/test_tag.py#L256-L295
[Neutron tag creation descriptor]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tag_creation.py#L15-L20
[Neutron additive tag requests]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L228-L246
[Neutron additive tag storage]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/services/tag/tag_plugin.py#L76-L90
[Neutron tag update and delete actions]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L247-L323
[Neutron port tag delete policy]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/port.py#L836-L855
[Identity role implication]: identity.md
[project scope]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/network.py#L264-L280
[network]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/network.py#L183-L195
[subnet]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/subnet.py#L106-L120
[port]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/port.py#L362-L377
[router]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/router.py#L175-L188
[security group]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/security_group.py#L116-L130
[floating IP]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/floatingip.py#L91-L105
[Neutron port tag attribute]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/extensions/tagging.py#L71-L77
[Neutron port tag creation]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/plugins/ml2/extensions/tag_ports_during_bulk_creation.py#L51-L58
[Neutron attribute validation]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/attributes.py#L229-L238
[Neutron tag reads]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L206-L227
[network read policy]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/network.py#L266-L275
[subnet read policy]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/subnet.py#L165-L174
[port read policy]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/port.py#L473-L481
[router read policy]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/router.py#L224-L229
[security group read policy]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/security_group.py#L152-L160
[floating IP read policy]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/floatingip.py#L124-L129
[tag lookup]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L151-L204
