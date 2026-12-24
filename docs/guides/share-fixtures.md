# Share fixtures

SandStack has no Shared File Systems service: the catalog advertises none and
no Manila API is served. The shares that Compute can attach are fixtures
managed through `/_sandstack` controls, as
[ADR 0014](../decisions/0014-share-fixtures.md) records.

Each control takes the SandStack administrator token in
`X-SandStack-Admin-Token`. The share ID is a lowercase UUID chosen by the
caller.

| Request | Effect | Response |
| --- | --- | --- |
| `PUT /_sandstack/shares/{share_id}` | Creates the share or replaces its fields, keeping its access rules | `204` |
| `GET /_sandstack/shares/{share_id}` | Shows the share and its access rules | `200`, or `404` |
| `DELETE /_sandstack/shares/{share_id}` | Removes the share and its access rules, even while Nova holds one | `204`, or `404` |

`POST /_sandstack/reset` removes every share.

The `PUT` body is empty or a JSON object with any of these members. Another
member, or an `access_state` outside the listed values, returns `400`. A
`project_id` that names no project returns `400` `Project not found` and
changes nothing. [Create the project](identity.md) through the Keystone API
first.

| Member | Default | Meaning |
| --- | --- | --- |
| `project_id` | The fixture project | The owning project |
| `status` | `available` | The Manila share status |
| `share_proto` | `NFS` | Nova attaches `NFS` and `CEPHFS` |
| `export_location` | An address in `192.0.2.0/24` for the protocol | The preferred export location; `null` for a share without one |
| `is_public` | `false` | Whether other projects can see the share |
| `access_state` | `active` | The state new access rules reach: `active` or `error` |

As in Manila, a project sees its own shares and public shares, and an
administrator sees every share. These are the fields that
[Nova's Manila client] reads.

`GET` returns a `share` object with those members, `id`, and `access_rules`.
Each rule has `access_type`, `access_to`, `access_level`, `state`, and
`lock_reason`. Nova locks every rule it creates, so a listed rule is one Nova
currently holds.

[Nova's Manila client]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/share/manila.py
