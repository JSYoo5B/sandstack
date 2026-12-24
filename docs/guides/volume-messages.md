# Read Block Storage user messages

[Block Storage sandbox](volume.md)

Cinder records user messages when an asynchronous operation fails.
SandStack records these:

| Failure | `resource_type` | `event_id` | `user_message` |
| --- | --- | --- | --- |
| [A new volume's type cannot be scheduled](volume.md#volume-types-the-backend-cannot-host), including a [restore's volume](volume-backups.md#restore-a-backup) | `VOLUME` | `VOLUME_VOLUME_001_003` or `_001_001` | `schedule allocate volume:` and the scheduling reason |
| [An extension cannot be scheduled](volume.md#extend-an-available-volume) | `VOLUME` | `VOLUME_VOLUME_007_003` | `extend volume:Could not find any available weighted backend.` |
| [Unmanaging an encrypted volume](volume-administration.md#unmanage) | `VOLUME` | `VOLUME_VOLUME_006_008` | `unmanage volume:Unmanaging encrypted volumes is not supported.` |
| [An attachment create or update cannot build connection info](volume-attach-actions.md) | `VOLUME` | `VOLUME_VOLUME_004_001` | `update attachment:An unknown error occurred.` |
| `fail-extend` | `VOLUME` | `VOLUME_VOLUME_007_010` | `extend volume:Volume Driver failed to extend volume.` |
| Snapshot `fail-create`, except a group snapshot's member | `VOLUME_SNAPSHOT` | `VOLUME_VOLUME_SNAPSHOT_009_013` | `create snapshot:Snapshot failed to create.` |
| Backup `fail-create` | `VOLUME_BACKUP` | `VOLUME_VOLUME_BACKUP_013_020` | `create backup:Backup driver failed to create backup.` |
| A backup zone without a backup service | `VOLUME_BACKUP` | `VOLUME_VOLUME_BACKUP_013_024` | `create backup:Backup failed to schedule. Service not found for creating backup.` |
| `fail-restore` | `VOLUME_BACKUP` | `VOLUME_VOLUME_BACKUP_015_026` | `restore backup:Backup driver failed to restore backup.` |

`resource_uuid` is the volume, snapshot, or backup. A message belongs to the
project that sent the failed request. Other failures record no message. See
the Cinder [snapshot], [extension], [attachment], [backup], and [backup
scheduling] failure paths and the [message fields].

Use the project token and endpoint from the [Block Storage
sandbox](volume.md) with `OpenStack-API-Version: volume 3.3` or later.
Gophercloud v2.15.0 has no Block Storage messages package; send the
requests through the `block-storage` service client and set
`ServiceClient.Microversion`.

## Operations

| Request | Response |
| --- | --- |
| `GET /messages` | `200` with `messages` |
| `GET /messages/{message_id}` | `200` with `message`, or `404` |
| `DELETE /messages/{message_id}` | `204`, or `404` |

A project reads and deletes its own messages; an admin token reaches
every project's. A missing message returns `404` `itemNotFound`
`Message <id> could not be found.` Each message has `id`, `event_id`,
`user_message`, `message_level` `ERROR`, `created_at`,
`guaranteed_until` 30 days later, `request_id` of the failed request,
`resource_type`, `resource_uuid`, and `links`. Messages stay until
deleted, a [sandbox reset](reset.md), or expiry. Cinder's scheduler
periodically removes messages past `guaranteed_until`; SandStack removes
them when it records the next message. See the [Cinder message
creation], [Cinder message cleanup task], and [Cinder expired message
removal].

Below 3.3 all three return Cinder's generic `404` `itemNotFound`
`The resource could not be found.` The message ID in the URL is decoded once. Show and
delete ignore query parameters, as Cinder does. See the [Cinder messages controller], [Cinder
messages routes], [Cinder message views], and [Cinder message lookup].

## List query

At 3.3 and 3.4 Cinder ignores list parameters except `limit`, which the
view still parses. From 3.5 it accepts `marker`, `limit`, `offset`,
`sort`, `sort_key`, and `sort_dir`, and passes the other parameters to
the database as filters. From 3.31 the filters must be configured for
the `message` resource in the default `resource_filters.json`:
`resource_uuid`, `resource_type`, `event_id`, `request_id`, and
`message_level`. `all_tenants` is dropped, and `key~` filters stay
rejected at 3.34 because none are configured. Only the first `limit`,
`marker`, `offset`, `sort`, `sort_key`, and `sort_dir` are list controls;
a repeated one is a filter. An admin token may send any other ASCII key,
including `key~` on a message column, and a key that is not a column
selects nothing. A list that fills `limit` carries a `messages_links` next link.
See the [Cinder pagination parameters],
[Cinder sort parameters], [Cinder filter rejection], and [Cinder default
resource filters].

SandStack checks the query in Cinder's order and returns the first error:

| Order | Condition | Status | Message |
| --- | --- | --- | --- |
| 1 | `limit` is not an integer | `400` | `limit param must be an integer` |
| 1 | `limit` is negative | `400` | `limit param must be positive` |
| 2 | `offset` is not an integer, is negative, or exceeds 2147483647 | `400` | `offset must be an integer`, `offset must be >= 0`, or `offset must be <= 2147483647` |
| 3 | `sort` together with `sort_key` or `sort_dir` | `400` | `The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter.` |
| 4 | From 3.31, a non-ASCII filter key | `400` | `Filter keys can only contain ASCII characters.` |
| 4 | From 3.31, a filter that is not configured | `400` | `Invalid filters <keys> are found in query options.` |
| 5 | A sort direction other than `asc` or `desc` | `400` | `Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.` |
| 6 | A `marker` is present | `404` | `Message <marker> could not be found.` |
| 7 | A sort key that is not a message column | `400` | `Invalid input received: Invalid sort key` |

The `limit` rows apply from 3.3 and the other rows from 3.5.
The default sort is `created_at:desc`, and a key without a direction uses
`desc`. Ties sort by creation time and ID. Between 3.5 and 3.30, a filter whose key is not a message column,
or a `metadata` filter, makes Cinder return the empty list before the
marker and sort key checks, so those requests return `200`. See the [Cinder message list
query], [Cinder model filter check], [Cinder sort direction check], and
[Cinder sort key check].

Cinder raises an unhandled error for a `key~` filter on an unknown column
between 3.5 and 3.30 when the other filters are valid. SandStack treats
that key as an unknown column and returns the empty list.

## Sources and verification

This scenario follows Cinder commit
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, verified as the latest
upstream commit when implemented. The policies `message:get_all` and
`message:get` allow project readers and `message:delete` allows project
members, so a token with only the `reader` role cannot delete a message. See the [Cinder message
policies].

Raw HTTP tests against the assembled server cover the generic `404` below
3.3, the empty list and the message `404` for show and delete from 3.3, a
recorded scheduling failure with its show, next link, and delete, the
failure messages of pending operations,
the once-decoded message ID, version headers, and every row of the error
table at the versions where it changes. A Gophercloud v2.15.0 test sends
the list, show, and delete requests through the `block-storage` service
client at microversion 3.5 and at the default 3.0. These are
source-backed checks against SandStack; no reference OpenStack deployment
was run.

[snapshot]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1261-L1275
[extension]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L3018-L3024
[attachment]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4983-L4997
[backup]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/manager.py#L366-L376
[backup scheduling]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L648-L665
[message fields]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/message/message_field.py
[Cinder message creation]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/message/api.py
[Cinder messages controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/messages.py#L52-L110
[Cinder messages routes]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L180-L182
[Cinder message views]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/messages.py#L22-L69
[Cinder message lookup]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L8303-L8313
[Cinder pagination parameters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L63-L118
[Cinder sort parameters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L141-L188
[Cinder filter rejection]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L455-L504
[Cinder default resource filters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/resource_filters.json#L12-L13
[Cinder message list query]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L8323-L8377
[Cinder model filter check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7807-L7830
[Cinder sort direction check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3158-L3229
[Cinder sort key check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L118-L128
[Cinder message policies]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/messages.py#L40-L81
[Cinder message cleanup task]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L129-L132
[Cinder expired message removal]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L8412-L8421
