# Create and rebuild using an image's disk configuration annotation

Set the owned active image's `auto_disk_config` string through the
[image annotation operations](image-properties.md), then call Gophercloud
v2.15.0 `servers.Rebuild` at Compute microversion `2.1`. Nova reads the current
image annotation even when the rebuild uses the server's existing image ID.

An image value of `disabled`, ignoring ASCII case and Python-style
surrounding whitespace, prevents an explicit AUTO request:

```go
servers.Rebuild(ctx, client, serverID, servers.RebuildOpts{
    ImageRef: imageID,
    DiskConfig: servers.Auto,
})
```

The response is `400` with a `badRequest` object whose message is
`Requested image {image_id} has automatic disk resize disabled.`
The server and instance action list remain unchanged. An explicit MANUAL
request is still allowed. Changing the image annotation permits a retry;
the annotation itself is stored unchanged rather than normalized in Glance.

## Omitted configuration inherits from the image

When the rebuild omits `DiskConfig`, the image value determines the result:

| Image value after surrounding-whitespace removal and ASCII case matching | Rebuild response |
| --- | --- |
| `1`, `t`, `true`, `on`, `y`, `yes` | `OS-DCF:diskConfig` is `AUTO` |
| Missing or any other value | `OS-DCF:diskConfig` is `MANUAL` |

The previous server setting is not the fallback. For example, remove the
annotation after an AUTO rebuild and omit the setting in the next rebuild:
the new result is MANUAL. The annotation text `AUTO` is not one of the true
tokens; it differs from the explicit request enum `servers.Auto`.

Python whitespace includes Unicode whitespace and the four information
separators U+001C through U+001F. Thus `\u001cdisabled\u001f` blocks AUTO,
and `\u001cYES\u001f` inherits AUTO. The Turkish dotted capital `İ` does
not become plain ASCII `i`: `DİSABLED` does not match `disabled`, so an
otherwise valid explicit AUTO request succeeds.

Read `OS-DCF:diskConfig` in rebuild responses and
[ordinary server GET and detailed lists](compute-disk-config.md).
SandStack completes the deterministic
rebuild before returning, as described in
[Rebuild a server](compute-servers.md#rebuild-a-server); this does not model
partition resizing in a guest or native Nova's asynchronous worker execution.

Property changes and Nova's internal image lookup preserve a pending
[Glance metadata failure](image.md#fail-the-next-image-metadata-read).
After failed and successful rebuilds, the next explicit `images.Get` still
receives that one `503`; retrying reads the current image properties.

## Create a server

Server creation follows the same rules. When the request omits
`OS-DCF:diskConfig`, the boot image's value selects AUTO or MANUAL from the
table above, and an explicit AUTO with a `disabled` image returns the same
`400` before the security groups, networks, and key pair are checked. When a
server boots from a volume built from an image, that image's value applies. An
existing volume or a snapshot uses the image metadata of the volume, and the
message then names the image as `None`. See [Nova's create
check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1762-L1763)
and [image inheritance](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L683-L705).

Run `go test ./internal/api/server -run
'ServerCreateFollowsImageDiskConfig|ServerCreateInheritsImageDiskConfig' -count=1`
to check creation from an image and from volumes, through raw HTTP and
Gophercloud v2.15.0.

## Sources and verification

This scenario follows Nova commit
`20e4cd8ba54b624cddadc720573483972b8ff528` and Glance commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified as the latest
default-branch commits when implemented. See the
[current image and rebuild guard](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3747-L3749),
[disabled predicate](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/utils.py#L517-L523),
[configuration inheritance](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L684-L705),
and [rebuild error mapping](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L1361-L1369).
The [truth-string conversion](https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L226)
follows oslo.utils 10.3.0. Image metadata preserves the value as a
[string field](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/objects/image_meta.py#L350-L352),
through its [legacy property mapping](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/objects/image_meta.py#L666),
not a strict boolean enum.

Assembled-server tests use Gophercloud v2.15.0 for image changes, blocked
AUTO with unchanged server/actions, explicit MANUAL, Unicode nonmatches,
inherited AUTO, removal fallback, and independent image failures. Raw HTTP
checks cover exact error/response fields and full ordinary-GET state
preservation. Focused retained regressions failed against the old helpers
before the fix. Existing resize tests were run because they share the
disabled predicate, and image sort tests cover unchanged behavior through the shared whitespace
utility. These are source-backed checks against SandStack; no reference
Nova or Glance deployment was run.
