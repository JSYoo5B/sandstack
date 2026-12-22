# Find volumes by metadata

Use `Metadata: map[string]string{"role": "boot", "env": "test"}` in
Gophercloud v2.15.0 `volumes.ListOpts` to select matching volumes. Combine
it with name, status, bootable, and pagination options, then call
`volumes.List(client, options).AllPages(ctx)`. Only the token's project is
searched. Metadata filtering is available at the supported API version 3.0.
For image metadata, see the
[`glance_metadata` filter](volume-list-filters.md#image-metadata-filter).

Every supplied key/value pair must match. Each pair can match either the
volume's user metadata or its administrator metadata. These maps are
checked independently, including when both contain the same key. An absent
key does not match an empty value. A dictionary with no entries adds no
restriction.

Use the existing [metadata operations](volume.md#read-and-replace-volume-metadata)
to change or clear user metadata and relist. The
[read-only action](volume.md#set-the-volume-read-only-flag) changes the
administrator `readonly` metadata value. Filtering reads current values
without changing volume state or consuming a pending detail failure.

## Query representation

The SDK serializes its map as Python dictionary text, such as
`{'role':'boot','env':'test'}`, in the URL-encoded `metadata` parameter.
It inserts keys and values without escaping quotes or backslashes. A
value such as `can't` therefore produces a malformed dictionary and an
empty result. For values requiring quoting, use a raw URL-encoded string
dictionary with appropriate escapes. A JSON dictionary containing only
strings, such as `{"quote":"can't"}`, also fits the supported grammar.

SandStack supports ordinary single- or double-quoted UTF-8 string keys
and values. It accepts spaces and tabs outside the braces, Python
whitespace inside them, a trailing comma, and repeated keys with the last
value winning. String escapes include quoted characters, backslashes,
control escapes, up to three octal digits, `\xHH`, `\uHHHH`, `\UHHHHHHHH`,
and escaped line continuations. Unrecognized escapes retain their
backslash, as Python string literals do.

This is a bounded string-dictionary grammar. Outer newlines or formfeeds,
comments, raw or byte string prefixes, triple-quoted or adjacent literals,
named Unicode escapes, surrogate code points, non-string entries, and
nested values are outside it. Malformed text, non-dictionaries, and input
outside this subset select no volumes and return `200` with an empty list;
they do not introduce a `400` validation error. Native Cinder accepts a
wider Python literal grammar; parity for that wider grammar is not claimed.

The last repeated `metadata` parameter determines the filter. Next links
preserve all original parameter values and their per-key order. Snapshot
lists honor it from API 3.22 and backup lists ignore it below API 3.31; see
[microversioned list filters](volume-list-filters.md).

URL query parsing and marker validation precede the
[list failure control](volume-list-fault.md). A malformed URL encoding or
missing/foreign marker leaves the failure pending. An invalid dictionary
is a valid empty-result list request and consumes a pending failure; its
retry returns the empty list.

## Sources and verification

This scenario follows Cinder commit
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest
default-branch commit when implemented. See the
[dictionary conversion](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/api.py#L2366-L2374),
[user/admin metadata matching](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3097-L3138),
and [next-link parameters](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L258-L270).
Gophercloud's
[map serializer](https://github.com/gophercloud/gophercloud/blob/v2.15.0/params.go#L439-L447)
explains the dictionary syntax and its escaping limitation.

Assembled-server tests use Gophercloud v2.15.0 for key conjunction,
user/admin alternatives, mutation and clearing, pagination, project isolation,
and independent list/detail failures. Raw HTTP checks cover literals,
repeated parameters and links, empty values, and validation order. Parser
examples were also checked with Python 3.15.2's `ast.literal_eval`; that
is a standard-library parser observation, not an OpenStack deployment run.
No reference Cinder deployment was run for this scenario.
