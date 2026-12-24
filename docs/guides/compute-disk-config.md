# Read server disk configuration

At Compute microversion `2.1`, ordinary server GET and the detailed server
list include the string field `OS-DCF:diskConfig`. It is `AUTO` when the
stored server setting is true and `MANUAL` otherwise. MANUAL is explicitly
returned for the default false setting; the field is not omitted.

With Gophercloud v2.15.0, read `Server.DiskConfig` from `servers.Get` or
the results of `servers.List(...).AllPages(ctx)`. No separate extension
discovery or field permission is required. Both project-prefixed and
projectless Compute URLs return it. The basic server summary list remains
limited to `id`, `name`, and `links`.

Creation stores the requested setting, or the one its image gives. The
setting changes through supported
[rebuild operations](compute-servers.md#rebuild-a-server), including the
[current image annotation rules](compute-image-disk-config.md). Reading
it does not perform guest partition resizing or change server state.

## Live lists and retained details

Start with a server whose GET and detailed-list values are MANUAL. Enable
its [stale detail control](compute-faults.md), then rebuild with explicit
AUTO. The rebuild response and detailed list expose current AUTO, while
GET continues to expose the retained MANUAL value and retained server state.

The one-shot unavailable-detail control remains independent. A detailed
list still returns live AUTO without consuming it. The next GET receives
`503`; retrying returns the frozen MANUAL snapshot while stale detail is
enabled. Cancel stale detail to read current AUTO through GET as well.
Repeated reads then return stable current state.

These retention and failure controls are SandStack behavior. Native Nova's
normal field projection supplies the baseline; no native stale-detail
mechanism is claimed. Authentication, project scope, and ownership checks
still apply before server data is returned. Another project cannot read
the server and does not see it in its detailed list.

## Sources and verification

This scenario follows Nova commit
`20e4cd8ba54b624cddadc720573483972b8ff528`, verified as the latest
default-branch commit when implemented. The
[server view](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/views/servers.py#L293-L318)
unconditionally maps the stored setting to AUTO or MANUAL. The
[detailed list](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/views/servers.py#L480-L509)
uses the same show projection.

Assembled-server tests use Gophercloud v2.15.0 to check MANUAL defaults,
live AUTO versus frozen MANUAL after rebuild, independent detail failures,
stale cancellation, stable repeated reads, and project isolation. Raw HTTP
checks require the field and its string value on both URL forms, preserve
the basic summary shape, and reject invalid authentication or scope.
These are source-backed checks against SandStack; no reference Nova
deployment was run for this scenario.
