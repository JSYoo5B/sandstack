# Identity revocation events

[Identity sandbox](identity.md) · [Token inspection and revocation](identity-tokens.md)

`GET /identity/v3/OS-REVOKE/events` lists stored revocation selectors.
Keystone's default `identity:list_revoke_events` policy allows an
administrator or service-role caller with project or system scope.
Ordinary members cannot list events. Behavior follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249` and its [event API][api],
[policy][policy], [manager][manager], and [SQL event collection][sql].

Success returns `200` with an `events` array and `links` containing the
query-free endpoint as `self`, plus `next: null` and `previous: null`.
HEAD returns the same status and no body. Events have no public ID.
Present selectors use `user_id`, `project_id`, `audit_id`, `audit_chain_id`,
`OS-TRUST:trust_id`, or `OS-OAUTH1:consumer_id`, depending on the operation.
Absent selectors are omitted. `issued_before` and `revoked_at` use UTC
strings with six fractional digits, normally `.000000Z`; native rendering
floors their microseconds. The [source event model][model] also defines
optional role, domain, access-token, and expiry selectors; the supported
producers do not invent those fields for unrelated invalidations.

## Which operations record events

Events describe operations, independently of how many issued tokens they
match. Repeating a successful user-token revocation records another event
even if that user has never authenticated. Duplicate events are retained.

| Operation | Recorded selector |
| --- | --- |
| Delete one Identity token | Its `audit_id`; also a separate `audit_chain_id` event when cascade is enabled. Neither event gains a project or domain selector. |
| Change a password, PATCH a user with a non-null password or changed effective enabled status, revoke all user tokens, or delete a user | `user_id` |
| Remove a group member | That member's `user_id`, even if the group has no role grants. |
| Delete a group with role grants | One `user_id` event per member. A group without grants creates none. |
| Change the mapped groups of an existing user in a [federated sign-in](identity-federation-authentication.md#expiring-memberships) | `user_id`, with `issued_before` one second before `revoked_at` |
| Use a token of a disabled user that no event covers, such as one [issued through OAuth1](identity-oauth1.md#authorization-and-lifetime) after the user was disabled | `user_id` |
| Delete a project | `project_id` |
| Delete a domain | Events from its project and identity cleanup, followed by the domain-as-project's `project_id`. Group cleanup considers the grants remaining after project cleanup. |
| Explicitly delete a trust | `OS-TRUST:trust_id`, including each explicitly deleted descendant trust. User-deletion trust cleanup does not invent separate trust events. |
| Delete an OAuth1 consumer | `OS-OAUTH1:consumer_id` |

Grant removal, application-credential deletion, and OAuth1 access-token
deletion do not themselves create events, even where existing token
validation correctly refuses affected tokens. The ledger records the
native producers rather than inferring events from every token-store
removal. Existing token lifecycle enforcement remains immediate.

[Reset](reset.md) clears the event collection. Sandbox token-invalidation
controls do not synthesize native events. External identity-driver changes,
notification transport, and cache delivery are outside this stored-data
unit.

## Tokens issued in the same second

`issued_before` is a whole second, and Keystone revokes a matching token
whose issue time is [not later than it][match]. Token issue times are whole
seconds too, so authentication in the same second as a `user_id`,
`project_id`, or `OS-OAUTH1:consumer_id` event succeeds with `201`, but the
token is refused when used. A token issued from the next second is accepted.
A federated group change is the exception: its `issued_before` leaves tokens of
the same second valid.
A client that changes a password or re-enables a user must wait for the next
second before it authenticates again.

## Filtering and retention

`since` uses the first query value; an absent or empty first value means
no filter. Events are ordered by `revoked_at` ascending and included only
when that value is strictly greater than `since`. Equal-time ordering is
not a portable Keystone contract. Other query parameters are ignored;
there is no marker or limit pagination.

The timestamp accepts the forms supported by the pinned [iso8601 2.1.0
parser][timestamp], including partial or compact dates and timezone offsets. It is
normalized to UTC. Policy runs before query parsing. An invalid value
returns `400` with exactly `invalidate date format <value>`, without a
client-error suffix. UTC normalization overflow and literal invalid UTF-8
in the query take the native `500` path; malformed percent escapes and percent-encoded invalid bytes
are preserved or requoted according to Werkzeug's query decoder. The
common [JSON precheck](identity.md#request-bodies) still runs first.

Pruning happens when another event is added, using the Identity token TTL
plus the native default 1,800-second expiration buffer. Events strictly
older than that cutoff are removed; an event at the cutoff remains.
Reading the collection does not prune it, deduplicate it, or apply a ring
buffer. See the [backend retention implementation][sql].

## Verification

Raw HTTP and an actual Gophercloud `ServiceClient.Get` check collection
shape, selectors, timestamps, repeated zero-token revocation, filtering,
policy order, HEAD, resource deletion, and reset. The pinned SDK has no
dedicated revocation-events client. Application tests cover every supported
producer, negative cases, domain and trust cascades, and insertion-time
retention. Store tests cover duplicates, strict boundaries, detached
snapshots, ordering, and reset. Parser expectations use independently
executed pinned source cases.

These are source-backed SandStack checks. No reference OpenStack
revocation-event observation is claimed.

[api]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_revoke.py
[policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/revoke_event.py
[manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/revoke/core.py
[sql]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/revoke/backends/sql.py
[match]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/revoke/backends/sql.py#L112-L139
[model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/revoke_model.py

[timestamp]: https://github.com/micktwomey/pyiso8601/blob/2.1.0/iso8601/iso8601.py
