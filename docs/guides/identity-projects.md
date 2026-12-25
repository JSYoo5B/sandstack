# Projects and project tags in the Identity sandbox

[Identity sandbox](identity.md)

Use these routes to test a client that manages Keystone projects, their
hierarchy, and their tags. Projects live in memory for that server instance.
Obtain an administrator token from
[Administrator tokens](identity.md#administrator-tokens); a fixture token is
scoped to its own project and passes only the read rules that admit a token
for the target project.

Behavior follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249` under
the default policy. See the [Keystone project handlers], the [Keystone
resource manager], the [Keystone resource SQL driver], the [Keystone project
schemas], and the [Keystone project policies].

| Request | Success | Gophercloud v2.15.0 |
| --- | --- | --- |
| `GET /identity/v3/projects` | `200` with `projects` and collection `links` | `projects.List` |
| `POST /identity/v3/projects` | `201` with `project` | `projects.Create` |
| `GET /identity/v3/projects/{project_id}` | `200` with `project` | `projects.Get` |
| `PATCH /identity/v3/projects/{project_id}` | `200` with `project` | `projects.Update` |
| `DELETE /identity/v3/projects/{project_id}` | `204` | `projects.Delete` |
| `GET /identity/v3/projects/{project_id}/tags` | `200` with `tags` and `links` | `projects.ListTags` |
| `PUT /identity/v3/projects/{project_id}/tags` | `200` with `tags` and `links` | `projects.ModifyTags` |
| `DELETE /identity/v3/projects/{project_id}/tags` | `204` | `projects.DeleteTags` |
| `GET /identity/v3/projects/{project_id}/tags/{tag}` | `204` when the project has the tag | none |
| `PUT /identity/v3/projects/{project_id}/tags/{tag}` | `201` with a `Location` header | none |
| `DELETE /identity/v3/projects/{project_id}/tags/{tag}` | `204` | none |
| `GET /identity/v3/auth/projects` | `200` with `projects` and collection `links` | `projects.ListAvailable` |
| `GET /identity/v3/users/{user_id}/projects` | `200` with `projects` and collection `links` | `users.ListProjects` |

Every `GET` route also accepts `HEAD`, which returns the same status and
headers with an empty body. Gophercloud's `projects.ModifyTags` result
expects a `projects` key that Keystone does not return; read the tags with
`projects.ListTags` instead.

## Policy and lookup order

Every route under `/projects/{project_id}` checks the policy before it looks
up the project, with the project as the target when it exists. An unknown
project ID returns `404` with `Could not find project: {project_id}.` to a
caller the policy allows and `403` to others. The rules are
`identity:get_project`, `update_project`, `delete_project`,
`list_project_tags`, `get_project_tag`, `update_project_tags`,
`delete_project_tags`, `create_project_tag`, and `delete_project_tag`. Reads
admit an administrator, a system reader, a domain reader of the project's
domain, and a token scoped to the project. Changes admit an administrator
and a domain manager of the project's domain.

`GET /users/{user_id}/projects` returns `404` with `Could not find user:
{user_id}.` to an allowed caller when the user is unknown.

`GET /projects` uses `identity:list_projects`, which admits an administrator,
a system reader, and a domain reader. A domain-scoped token sees only the
projects of its domain.

## List projects

The query parameters are validated first. `domain_id` must match
`^[a-zA-Z0-9-]+$`, `name` must have 1 to 64 characters, `parent_id` must be
a UUID, and `enabled` and `is_domain` must be one of Keystone's boolean
strings. A failure returns `400` with `Invalid input for field/attribute
{parameter}. Value: {value}. {reason}`, such as `'default' is not a 'uuid'`.

- `domain_id`, `name`, `parent_id`, `enabled`, and `is_domain` filter by
  exact value; a repeated parameter must match every value. `enabled` and
  `is_domain` treat `0`, `f`, `false`, `n`, `no`, and `off` as false and any
  other value as true.
- Projects acting as domains are listed only with `is_domain` set to a true
  value; without the parameter the list behaves as `is_domain=0`.
- `{name}__contains`, `__startswith`, and `__endswith` compare case
  sensitively. The `__icontains`, `__istartswith`, and `__iendswith` forms
  compare case insensitively as an SQL `LIKE`, so `%` and `_` in the value
  are wildcards, and a value longer than 64 characters matches nothing.
  Unknown comparators are ignored. On `enabled` and `is_domain`, `__contains`
  returns `400` and `__startswith` and `__endswith` return `500` when any
  project is left to compare. Case-sensitive filters apply in request order, so
  `name__contains=none&enabled__contains=true` returns an empty list and the
  reverse order returns `400`. See the [Keystone filter order].
- `tags`, `tags-any`, `not-tags`, and `not-tags-any` take a comma-separated
  list. Only the first value of each is used, and they combine as in
  Keystone's SQL driver: `tags` keeps projects with every listed tag,
  `tags-any` those with any of them, `not-tags` drops projects with every
  listed tag, and `not-tags-any` drops those with any of them. When both
  `not-tags` and `not-tags-any` are given, Keystone adds back the projects
  `not-tags-any` would drop, and SandStack does the same.

[Keystone filter order]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/common.py#L838-L854

The collection `links.self` is the request URL with its query string, and
`previous` is `null`. `GET /projects` sorts by ID and follows the
[SQL driver's paging][Keystone resource SQL driver]:

- `marker` lists the projects whose ID sorts after it. An ID that names no
  project or domain returns `404` with `Marker <id> could not be found.`
- `limit` is capped at 1000. A request without one returns at most 1000.
- A page that holds `limit` projects adds `"truncated": true` and a
  `links.next` with `marker` set to its last ID, even if nothing follows.
  `limit=0` returns up to 1000 projects and is always marked truncated.
- Tag filters, the domain restriction of a domain token, and filters that SQL
  cannot apply, such as the case-sensitive `__contains`, run after the page is
  cut. A page can therefore be short or empty while marked truncated. An empty
  page has no `links.next`.

An empty `limit` or `marker` is ignored. A `limit` that is not an integer
returns `500`, and so does a negative one on the project and domain lists.
See [Negative limits](identity-catalog.md#negative-limits).

`GET /users/{user_id}/projects` applies only `limit`, after its filters: a cut
list is marked `truncated` and links the [next page][Keystone collection links],
but `marker` is ignored, so following the link repeats the first page.

## Read a project and its hierarchy

A project body has `id`, `name`, `domain_id`, `description`, `enabled`,
`parent_id`, `is_domain`, `tags`, `options`, a self link, and any additional
attributes. A project acting as a domain has `null` `domain_id` and
`parent_id`. A top-level project's parent is its domain.

`GET /projects/{project_id}` accepts these flags. A flag is set when the
parameter is present with any value except `0`.

- `parents_as_ids` adds `parents`, nested IDs from the parent up to the
  domain, such as `{"<parent>": {"<domain>": null}}`, or `null` for a
  domain.
- `subtree_as_ids` adds `subtree`, nested IDs of the descendants, or `null`
  for a leaf.
- `parents_as_list` and `subtree_as_list` add the same projects as a list of
  `{"project": {...}}` members, keeping only projects on which the token's
  user has an effective role assignment. With `include_limits`, each member
  also has [its project limits](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L639-L649)
  in `limits`, without `links`.

Asking for both forms of `parents` or of `subtree` returns `400` with
`Cannot use parents_as_list and parents_as_ids query params at the same
time.` or the `subtree` equivalent, after the project lookup.

## Create, update, and delete

Creation is described in [Projects, users, and
grants](identity.md#projects-users-and-grants). A project acting as a domain
must be a root: a `domain_id` or `parent_id` returns `400` with
`only root projects are allowed to act as domains.`. Before that check, the name
`Federated` in any letter case returns `500`, [as it does for a
domain](https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/core.py#L106-L111).

`PATCH` takes `project` with optional `name`, `description`, `enabled`,
`tags`, `options`, and additional attributes, which are stored and returned.
The `PATCH` response, unlike other project responses, also carries the
additional attributes in an `extra` object, which is `{}` when there are none.
Creation renames `:` and `-` in attribute names to `_`, as [Keystone create
normalization] does.

[Keystone create normalization]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L1005-L1012

Another top-level key returns `400` with `Additional properties are not
allowed ('{key}' was unexpected)`. After the policy check:

- an `id` other than the path ID returns `400` with `Cannot change ID`, and
  a different `domain_id` with `Cannot change Domain ID`;
- `enabled: null` is ignored;
- a project with the `immutable` option refuses every change except unsetting
  that option alone, with `403` and ``Unable to update immutable project
  resource: `{project_id}. Set resource option "immutable" to false
  first.``;
- a different `parent_id` returns `403` with ``Update of `parent_id` is not
  allowed.``, and a different `is_domain` returns `400` with ``Update of
  `is_domain` is not allowed.``;
- enabling a project below a disabled parent or domain returns `403` with
  `Cannot enable project {project_id} since it has disabled parents`, and
  disabling a project with an enabled descendant returns `403` with
  `Cannot disable project {project_id} since its subtree contains enabled
  projects.`;
- a name already used in the domain returns `409`.

`DELETE` refuses a project with children with `403` and `Cannot delete the
project {project_id} since it is not a leaf in the hierarchy. Use the
cascade option if you want to delete a whole subtree.`. That option exists only
inside Keystone: its [delete handler] never passes it on, and `?cascade=true`
changes nothing. A project acting as
a domain must first be disabled; until then `DELETE` returns `400` with
`cannot delete an enabled project acting as a domain. Please disable the
project {project_id} first.`, as the [resource manager][domain project delete]
does. Deleting it removes its
contents as [deleting a domain](identity-domains.md) does. An immutable
project returns `403`.

[domain project delete]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/core.py#L560-L575

## Tags

A tag has 1 to 255 characters without `,` or `/`, and a project has at most
80 unique tags. Tags are stored without surrounding whitespace.

- `PUT /tags` takes `{"tags": [...]}` and replaces the list. The body schema
  checks each tag first; a list over 80 tags, a repeated tag, or a missing
  `tags` key is then checked before the project lookup. Tags that become equal
  when their whitespace is stripped break the [tag table's key][tag key] and
  return `409`, naming the project ID and an empty name; if the project already
  has that tag, it is kept once.
- `PUT /tags/{tag}` checks the tag, looks up the project, and checks the list
  with the new tag appended, so adding a tag the project already has returns
  `400`. Success returns `201` with an empty body,
  `Content-Type: text/html; charset=utf-8`, and
  `Location: {identity}/v3/{project_id}/tags/{tag}`, the URL Keystone builds.
- `GET /tags/{tag}` and `DELETE /tags/{tag}` return `404` with
  `Could not find project tag: {tag}.` for a tag the project lacks.
- The tag list response is `{"links": {"self": "{identity}/v3"}, "tags":
  [...]}`, where the self link carries the request's query string.
- An immutable project refuses tag changes with `403` and `Cannot {create,
  update, or delete} project tags for {project_id}, project is immutable.
  Set "immutable" option to false before creating project tags.`

The list and single-tag checks use Keystone's older validator, whose message
is the JSON Schema error followed by the failing keyword, the schema, and
the instance, as Python's `jsonschema` 4.26 and `pprint` print them:

```text
['one', 'one'] has non-unique elements

Failed validating 'uniqueItems' in schema:
    {'type': 'array',
     'items': {'type': 'string',
               'minLength': 1,
               'maxLength': 255,
               'pattern': '^[^,/]*$'},
     'required': [],
     'maxItems': 80,
     'uniqueItems': True}

On instance:
    ['one', 'one']
```

## Project discovery

`GET /auth/projects` and `GET /users/{user_id}/projects` list the projects on
which the user has an effective role assignment: direct, through a group,
or inherited from a domain or a parent project. The user list accepts the
exact and inexact `domain_id`, `enabled`, and `name` filters described above;
its inexact filters compare as plain substrings, without `LIKE` wildcards.
See [Project discovery](identity.md#project-discovery) for the policy and
links.

[delete handler]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/projects.py#L140-L152
[tag key]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/backends/sql_model.py#L118-L131

[Keystone project handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/projects.py
[Keystone collection links]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L713-L765
[Keystone resource manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py
[Keystone resource SQL driver]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/backends/sql.py
[Keystone project schemas]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/schema.py
[Keystone project policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/project.py
