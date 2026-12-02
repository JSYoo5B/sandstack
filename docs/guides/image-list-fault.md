# Fail the next image list request

Use this SandStack control to test an explicit retry of a Glance image list
without changing images or their visibility. Authenticate a Gophercloud
v2.15.0 Image client with a project-scoped token and obtain a baseline with
`images.List(client, options).AllPages(ctx)`.

Send `PUT` to
`/_sandstack/image/projects/{project_id}/unavailable-list` with
`X-SandStack-Admin-Token` set to the configured `SANDSTACK_ADMIN_TOKEN`.
The next valid `GET /image/v2/images` using that project's token returns
`503`, `Cache-Control: no-store`, and `Content-Type: text/plain; charset=utf-8`.
The body is `Image list is temporarily unavailable.` followed by a newline.
There is no `Retry-After` header.

After observing the error, construct a fresh `images.List(client, options)`
pager and call `AllPages` again. The retry starts at the first page and
returns the same baseline if no image state changed. The default Gophercloud client does not
automatically retry this response; a custom retry callback can change that. Filtering and pagination work as described
in [List and filter images](image.md#list-and-filter-images).

## Scope and consumption

The target is the requesting token's project, independently of an `owner`
filter. Any configured [fixture project](identity.md#additional-fixtures)
can be targeted, including a project with no images. Other projects' list
requests leave the failure pending. A valid empty result or `limit=0`
request consumes the failure too.

Authentication, project scope, query parsing, and marker validation precede
consumption. Missing or invalid tokens, unscoped tokens, malformed queries,
and missing or inaccessible markers leave it pending. A pending failure
does not change the ordinary errors for these requests.

Metadata, data, schema, and membership requests, image mutations, and
internal image lookups leave the list failure pending. The
[metadata failure](image.md#fail-the-next-image-metadata-read) is independent:
one can remain pending while the other is consumed. Image deletion does
not clear a project-scoped list failure.

## Arm, cancel, and reset

Repeated `PUT` requests keep exactly one failure pending. Concurrent valid
list requests consume it once. Send `DELETE` to the same control URL to
cancel it. Both methods return `204` with an empty body and are idempotent;
no body is needed. Unknown projects return `404` with `Project not found`
followed by a newline. Project IDs are decoded once per path segment, so
an escaped equivalent ID selects the same project and a double-escaped ID
is unknown. Missing, incorrect, or repeated admin token headers return
`401` before changing state.

The [sandbox reset](reset.md) clears pending failures for all projects and
restores the fixture state. Authenticate again after reset because it also
invalidates issued tokens.

## Verification

The normal list baseline follows Glance commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified as the latest
default-branch commit when this control was added. See the
[Glance list controller](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L517-L585)
and the linked image guide for filter, visibility, and pagination sources.
The injection route and its error response are SandStack's own contract.

Assembled-server tests use Gophercloud v2.15.0 to compare a filtered,
paginated baseline with an explicit retry after a single failure. Raw HTTP
checks cover the response, validation order, project isolation, cancellation,
and reset. App tests check concurrent one-shot consumption and internal-read
independence. These checks run against SandStack; no reference OpenStack
deployment was run for this scenario.
