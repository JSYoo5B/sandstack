# Key Manager

SandStack can serve the Key Manager (Barbican) v1 API under
`/key-manager/v1`. The service is off by default. Start SandStack with
`SANDSTACK_KEY_MANAGER=true` to serve it and to list the `key-manager` service
in the catalog. [ADR 0017](../decisions/0017-key-manager.md) records the design.

**This service gives no protection.** It is a test double that keeps payloads
unencrypted in the memory of the process. Use only made-up test data. Payloads
are not written to disk, logs or error messages, and
`POST /_sandstack/reset` removes every secret, container and order.

Behavior follows Barbican's default configuration at the
[pinned commit][barbican].

## Resources

| Path below `/key-manager/v1` | Methods |
| --- | --- |
| `/secrets` | `GET`, `POST` |
| `/secrets/{id}` | `GET`, `PUT`, `DELETE` |
| `/secrets/{id}/payload` | `GET` |
| `/secrets/{id}/metadata` | `GET`, `PUT`, `POST` |
| `/secrets/{id}/metadata/{key}` | `GET`, `PUT`, `DELETE` |
| `/secrets/{id}/acl`, `/containers/{id}/acl` | `GET`, `PUT`, `PATCH`, `DELETE` |
| `/secrets/{id}/consumers`, `/containers/{id}/consumers` | `GET`, `POST`, `DELETE` |
| `/secrets/{id}/consumers/{id}`, `/containers/{id}/consumers/{id}` | `GET` |
| `/containers` | `GET`, `POST` |
| `/containers/{id}` | `GET`, `DELETE` |
| `/containers/{id}/secrets` | `POST`, `DELETE` |
| `/orders` | `GET`, `POST` |
| `/orders/{id}` | `GET`, `DELETE` |

`OpenStack-API-Version: key-manager 1.x` selects a microversion from `1.0`, the
default, to `1.3`. From `1.1` a secret shows its `consumers`. From `1.2`
deleting a secret that has consumers returns `400` without `?force=true`. In
`1.3` a secret shows a null `secret_store_id` and `secret_store_ref`.

Lists return 10 records unless `limit` asks for up to 100, with `next` and
`previous` links.

## Payloads

Create a secret with its payload in one step:

```sh
curl -sS -X POST "$SANDSTACK/key-manager/v1/secrets" \
  -H "X-Auth-Token: $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"example","payload":"made-up value","payload_content_type":"text/plain"}'
```

For the two-step form, create the secret without a payload, then send the raw
bytes with `PUT /secrets/{id}` as `text/plain` or `application/octet-stream`.
A second `PUT` returns `409`. A payload holds at most 20000 bytes.

`GET /secrets/{id}/payload` returns the bytes in the type that `Accept` names.
Without `Accept` that is `application/octet-stream`. With `Accept: */*` the
stored type is used and the `Content-Type` header is `*/*`, as Barbican sends
it. An unsupported type, or
`text/plain` for bytes that are not UTF-8, returns `406`. An expired secret
returns `404`.

## Access

A project's members use its secrets and containers. Other projects receive
`403`, and orders of other projects return `404`. The
`read` ACL changes this in two ways:

- `users` names users of any project who may read the secret and its payload.
  `GET /secrets?acl_only=true` lists the secrets shared with the caller.
- `project-access: false` limits access to the creator and the project's
  administrators. The lists of the project still show the resource to its
  other members.

The `admin` role in any project is enough to read a secret's description and to
delete the secret, but not to read its payload.

## Orders

A `key` order generates a symmetric key for the algorithms `aes`, `des` and
`hmacsha1`, `hmacsha256`, `hmacsha384` and `hmacsha512` with 64, 128, 192 or
256 bits. It finishes before the response is sent, so the first read shows
`ACTIVE` and a `secret_ref`. Other algorithms and lengths end in `ERROR` with
Barbican's status code and reason. An `asymmetric` order always ends in
`ERROR`, because SandStack generates no key pairs.

Hold orders to test polling. The controls take the SandStack administrator
token:

| Request | Effect |
| --- | --- |
| `PUT /_sandstack/key-manager/hold-orders` | New orders stay `PENDING` |
| `DELETE /_sandstack/key-manager/hold-orders` | New orders finish at once again |
| `PUT /_sandstack/key-manager/orders/{id}/complete-create` | Processes a pending order |
| `PUT /_sandstack/key-manager/orders/{id}/fail-create` | Ends a pending order in `ERROR` with code `500` |

They return `204`. The order controls return `404` for an unknown order and
`409` for one that is not pending.

## Differences from Barbican

- A validation error for a payload does not quote the value.
- Certificate authorities, transport keys, quotas, secret store administration
  and secret migration between stores are not served. Their paths return `404`,
  and no quota limits creation.
- A file extension in a path, such as `/secrets.json`, is not a request for that
  media type. Collections then return `404` and an ID with an extension is
  invalid, where [Pecan][extensions] drops the extension.
- `GET /key-manager/` with `Accept: application/json-home` returns the version
  list, where Barbican [redirects][json-home] to `/v1/`.
- Requests that Barbican opens to [every media type][media types], such as
  reading or deleting a secret, accept any `Accept` value. Barbican returns
  `406` for a type that Python's `mimetypes` does not know. Reading a payload in
  such a type returns `406` here too, with a different description.
- Extra path segments below a container or an order return `404`, where
  Barbican may fail with `500`.
- Secret metadata is JSON for every `Accept` value, where Barbican fails for
  other types.
- Image and Block Storage do not read their encryption keys from this service.

[barbican]: https://github.com/openstack/barbican/tree/a65b3799cde32cba7aadba1b3dc16861518636e6
[extensions]: https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L434-L448
[json-home]: https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/versions.py#L209-L226
[media types]: https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/utils.py#L46-L64
