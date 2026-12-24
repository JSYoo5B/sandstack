# Rebuild after changing image RAM requirements

Nova checks the image's current minimum RAM on a rebuild, including when
the image ID is the one already used by the server. Use a project-scoped
Gophercloud v2.15.0 Compute client at microversion `2.1`, an `ACTIVE`
image-backed server, and its active Glance image.

Read the server's flavor with `flavors.Get` to obtain its RAM in MiB.
With an Image client, [update the image's minimum RAM](image-minimum-updates.md)
using `images.ReplaceImageMinRam`. Set it above the flavor's RAM, then call
`servers.Rebuild` with `servers.RebuildOpts{ImageRef: sameImageID}`.
The request returns `400` with this JSON error:

```json
{"badRequest":{"code":400,"message":"Flavor's memory is too small for requested image."}}
```

The rejected request leaves the server's fields, timestamps, and instance
action list unchanged. A minimal rebuild body is enough to observe the check;
changing name, metadata, or credentials is not required.

The check uses the flavor the server was built or resized with. Deleting that
flavor, or creating another one under its ID, does not change the result. See
the [Nova rebuild flavor](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3876).

Lower `min_ram` to zero or to the flavor's RAM and retry. Equality satisfies
the RAM requirement. Subject to the other existing rebuild checks, the
request returns `202` with a server response and `Location` header. SandStack
completes its deterministic rebuild before returning: the active server
keeps the same image ID and other fields, updates its timestamp, and gains
one `rebuild` action. Native Nova normally performs rebuild work asynchronously;
see [Rebuild a server](compute-servers.md#rebuild-a-server).

## Independent image reads

Image PATCH requests and Nova's internal image lookup leave a pending
[Glance metadata failure](image.md#fail-the-next-image-metadata-read)
untouched. Arm that failure before changing `min_ram`, observe the failed
and successful rebuild attempts, then call `images.Get`. It receives the
single `503`; an explicit retry returns the current image requirements.
The failure control is SandStack's own contract.

## Sources and verification

This scenario follows Nova commit
`20e4cd8ba54b624cddadc720573483972b8ff528`, verified as the latest
default-branch commit when the scenario was added. The
[rebuild API](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3747-L3804)
fetches the current image and checks its requirements before the later
changed-image condition. The
[shared validation](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L1077-L1086)
uses the [flavor RAM comparison](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L781-L815).
The [native exception](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L1326-L1327)
is mapped to [HTTP 400](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L1370-L1371)
before [server persistence and action recording](https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3857-L3873).
The linked image update guide records the Glance and numeric-validation
baselines independently.

Assembled-server tests use Gophercloud v2.15.0 to change the existing image,
compare complete server and action baselines on failure, retry successfully,
and observe the independent image failure. Raw HTTP checks cover the exact
error, unchanged wire state, acceptance at the flavor RAM boundary, and the
successful response. These are source-backed checks against SandStack;
no reference Nova or Glance deployment was run for this scenario.
