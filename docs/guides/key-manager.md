# Key Manager

SandStack can serve the Key Manager (Barbican) v1 API under
`/key-manager/v1`. The service is off by default. Start SandStack with
`SANDSTACK_KEY_MANAGER=true` to serve it and to list the `key-manager` service
in the catalog. [ADR 0017](../decisions/0017-key-manager.md) records the design.

**This service gives no protection.** It is a test double that keeps payloads
unencrypted in the memory of the process. Use only made-up test data. Payloads
are not written to disk, logs or error messages, and
`POST /_sandstack/reset` removes every secret, container, order, quota
and transport key.

Behavior follows Barbican's default configuration at the
[pinned commit][barbican].

## First steps

With the [`openstack` CLI set up](../../README.md#use-the-openstack-cli),
store a secret and read it back:

```sh
SECRET=$(openstack secret store --name example --payload 'made-up value' -f value -c 'Secret href')
openstack secret get "$SECRET" --payload
```

[Hold an order](#orders) to see it pending, then fail it:

```sh
CONTROL=http://127.0.0.1:8080/_sandstack/key-manager
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/hold-orders"
ORDER=$(openstack secret order create key --algorithm aes --bit-length 256 -f value -c 'Order href')
openstack secret order get "$ORDER" -c Status
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/orders/${ORDER##*/}/fail-create"
openstack secret order get "$ORDER" -c Status -c 'Error message'
curl --fail -X DELETE -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/hold-orders"
```

Delete both:

```sh
openstack secret order delete "$ORDER"
openstack secret delete "$SECRET"
```

Gophercloud v2.15.0 reaches the service with `openstack.NewKeyManagerV1`.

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
| `/quotas` | `GET` |
| `/project-quotas` | `GET` |
| `/project-quotas/{project_id}` | `GET`, `PUT`, `DELETE` |
| `/transport_keys` | `GET`, `POST` |
| `/transport_keys/{id}` | `GET`, `DELETE` |

`OpenStack-API-Version: key-manager 1.x` selects a microversion from `1.0`, the
default, to `1.3`. From `1.1` a secret shows its `consumers`. From `1.2`
deleting a secret that has consumers returns `400` without `?force=true`. In
`1.3` a secret shows a null `secret_store_id` and `secret_store_ref`.

Certificate authorities are not served, because Barbican
[removed][no authorities] them together with certificate orders.

Lists return 10 records unless `limit` asks for up to 100, with `next` and
`previous` links.

A `.json` suffix on a path selects JSON in place of `Accept`, so `/secrets.json`
lists the secrets. A method or resource that does not answer in JSON returns
`404` for it. A `GET` of `/key-manager/` that prefers `application/json-home`
is redirected to `/key-manager/v1/` with `302`.

## Payloads

Create a secret with its payload in one step. `TOKEN` is a
[project token](identity.md#configuration):

```sh
curl -sS -X POST http://127.0.0.1:8080/key-manager/v1/secrets \
  -H "X-Auth-Token: $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"example","payload":"made-up value","payload_content_type":"text/plain"}'
```

For the two-step form, create the secret without a payload, then send the raw
bytes with `PUT /secrets/{id}` as `text/plain` or `application/octet-stream`.
A second `PUT` returns `409`. A payload holds at most 20000 bytes.

`expiration` takes any ISO 8601 form that oslo.utils reads, is UTC without an
offset, and may have surrounding whitespace. A blank value sets none. An
invalid or past time returns `400`, and one whose UTC form falls outside the
years 1 to 9999 returns `500`.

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
Barbican's status code and reason.

An `asymmetric` order generates a key pair and shows a `container_ref`. The
container has the type of the algorithm, and holds the secrets `private_key` and
`public_key`:

| Algorithm | `bit_length` | Payload |
| --- | --- | --- |
| `rsa` | 1024, 2048, 4096 | PEM |
| `ec` | 256, 384, 521 | PEM |
| `dsa` | 1024, 2048, 4096 | DER |
| `mlkem` | 768, 1024 | PEM |

A private key is in PKCS #8 form and a public key in X.509 form. The member
`passphrase` of `meta` encrypts the private key and adds the secret
`private_key_passphrase`. As in Barbican, the order itself keeps showing the
passphrase in its `meta`. The secrets have the name, content type and expiration
of the order. Key pairs differ on every run.

What an order creates belongs to the user who sent it, unless `meta` has a
[`creator_id`][order creator]. Barbican does not check that this user exists, and
`null` leaves the results without an owner. The order itself keeps the user who
sent it.

An `asymmetric` order also finishes before the response is sent, except for
4096-bit `rsa` keys and `dsa` keys from 2048 bits. Their orders are `PENDING` at
first, and a 4096-bit `dsa` key can take many seconds. Deleting or failing such
an order, or a reset, discards its keys. A project generates one key pair at a
time in each of the two ways, so many orders of one project do not hold up
other projects.

Hold orders to test polling. The controls take the SandStack administrator
token:

| Request | Effect |
| --- | --- |
| `PUT /_sandstack/key-manager/hold-orders` | New orders stay `PENDING` |
| `DELETE /_sandstack/key-manager/hold-orders` | New orders are processed again |
| `PUT /_sandstack/key-manager/orders/{id}/complete-create` | Processes a pending order |
| `PUT /_sandstack/key-manager/orders/{id}/fail-create` | Ends a pending order in `ERROR` with code `500` |

They return `204`. The order controls return `404` for an unknown order and
`409` for one that is not pending. After `complete-create`, an order for one
of these key pairs stays `PENDING` until its keys are generated.

## Quotas

`GET /quotas` shows the limits of the caller's project. Every limit is `-1`,
which means unlimited, until an administrator sets one. `ADMIN_TOKEN` is an
[administrator token](identity.md#administrator-tokens):

```sh
curl -sS -X PUT "http://127.0.0.1:8080/key-manager/v1/project-quotas/$PROJECT_ID" \
  -H "X-Auth-Token: $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"project_quotas":{"secrets":10,"orders":0}}'
```

`secrets`, `orders`, `containers`, `consumers` and `cas` can be limited. `0`
allows no creation. A `PUT` keeps the limits that it does not name, and `DELETE`
restores the defaults. A creation beyond a limit returns `403`. The secrets and
the container that an order generates are not refused, but count for later
requests. The consumers of secrets and of containers are counted separately
against `consumers`. Deleting a secret or a container frees only its first 10
consumers. As in [Barbican][deleted consumers], the others count until a reset.

## Transport keys and secret stores

An administrator registers a transport key for a plugin name, and every project
can read it:

```sh
curl -sS -X POST http://127.0.0.1:8080/key-manager/v1/transport_keys \
  -H "X-Auth-Token: $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"plugin_name":"example.Plugin","transport_key":"made-up key"}'
```

Barbican's default secret store, `store_crypto`, has no transport key. Creating
a secret with `transport_key_needed` and without a payload therefore returns
`400`. A payload may name a `transport_key_id` only when the key was registered
for `barbican.plugin.store_crypto.StoreCryptoAdapterPlugin`. It is then stored
as it was sent, without unwrapping. These answers of Barbican may surprise a
client:

- `GET` and `DELETE` of one transport key return `406` for
  `Accept: application/json`. Leave the header out to read the key as JSON.
- `GET` of an unknown transport key returns `500`.

Several secret stores are off by default in Barbican. Paths below
`/secret-stores` return `404` with that reason. From microversion `1.3`,
`PUT /secrets/{id}/secret-store/{store_id}` returns `400` for an administrator
and `403` for others.

## Differences from Barbican

- A validation error for a payload does not quote the value.
- Several secret stores cannot be configured.
- An `mldsa` order ends in `ERROR` with code `500`, as in a Barbican whose
  cryptography library lacks the algorithm. SandStack uses only Go's standard
  library, which has no ML-DSA in the Go version that it supports.
- Extensions other than `.json` are part of the path. [Pecan][extensions] also
  drops those that Python's `mimetypes` knows, which depends on the Python
  version and the host.
- Requests that Barbican opens to [every media type][media types], such as
  deleting a secret, accept any `Accept` value. Barbican returns
  `406` for a type that Python's `mimetypes` does not know. Reading a payload in
  such a type returns `406` here too, with a different description.
- Extra path segments below a container, an order or a transport key return
  `404`, where Barbican may fail with `500`.
- Secret metadata is JSON for every `Accept` value, where Barbican fails for
  other types.
- Image and Block Storage do not read their encryption keys from this service.

[barbican]: https://github.com/openstack/barbican/tree/a65b3799cde32cba7aadba1b3dc16861518636e6
[no authorities]: https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/releasenotes/notes/remove-certificate-resources-cdb4708332436144.yaml
[order creator]: https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/tasks/resources.py#L262-L266
[deleted consumers]: https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/secrets.py#L258-L290
[extensions]: https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L434-L448
[media types]: https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/utils.py#L46-L64
