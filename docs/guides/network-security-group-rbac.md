# Share a security group with another project

Use Gophercloud v2.15.0 to share a security group, attach it to the target
project's port, and revoke access after detaching it. This scenario uses
project-scoped Networking clients for the owner and an
[additional project](identity.md#additional-identities).

Create a custom security group as the owner. Call `rbacpolicies.Create`
with `ObjectType: "security_group"`, its ID as `ObjectID`,
`Action: rbacpolicies.ActionAccessShared`, and the target project's UUID
as `TargetTenant`. The policy belongs to the owner and consumes its
existing [RBAC policy quota](network-quotas.md#exercise-rbac-policy-quota-exhaustion).
Sharing creates no group or rule copies and transfers no quota usage.

The target can read and list the group, including its embedded rules,
and read its tags. Group and rule ownership remain the owner's project.
`shared` is caller-relative: a concrete grant to the target yields true
for that caller and false for the owner, unless another policy also grants
the owner access. `shared=true` or `shared=false` filters the caller's
visible groups. All repeated values use the native boolean converter,
and the first converted value controls selection. Other supported filters and pagination still apply.

Gophercloud's `groups.SecGroup` does not contain `Shared`. Use the ordinary
`Extract` or `groups.ExtractGroups` for group fields. Read the flag
separately with the result's generic `ExtractInto` and a
`security_group` envelope containing `Shared bool`. For list pages, use
`groups.SecGroupPage.ExtractInto` with a `security_groups` envelope and
correlate flags by group ID.

## Attach and detach the group

Create a network and IPv4 subnet owned by the target. Pass the shared
group ID in `ports.CreateOpts.SecurityGroups`, or in
`ports.UpdateOpts.SecurityGroups` for an existing target-owned port.
The port remains owned by the target and keeps the shared group's ID.
Missing or inaccessible group IDs return `404 SecurityGroupNotFound`
before checking the stateful/stateless combination. Mixing visible
stateful and stateless groups returns `409 SecurityGroupConflict`.
See [port security groups](network-ports.md#choose-security-groups-for-a-new-port).

While any target-owned port references the group, deleting the policy or
moving its target returns `409 RbacPolicyInUse`. A port need not be bound
to a server to prevent revocation. The inner diagnostic is
`project_id=<target>`; SandStack omits Neutron's callback-name and
process-specific hash wrapper, as in [network RBAC](network-rbac.md#omissions).
The failed operation preserves the policy, group, and port.

Remove the group from the target's ports with a security-group list that
excludes its ID, or delete those ports. Revocation then succeeds with
`204`. The former target loses group visibility immediately and cannot
reattach it. Retargeting moves visibility to the new target. Updating a
policy to its current target is a no-op, even while ports use the group.
A policy targeting the owner may be removed while owner ports use it.

RBAC changes leave the group's revision, timestamps, rules, and tags
unchanged. Deleting an unused group removes its policies and releases
RBAC quota. The default group may be shared, but its existing update and
delete restrictions still apply. Reset removes client-created groups,
ports, and policies with the rest of the fixture state.

## Ownership and policy boundaries

Sharing grants read and attachment access. A visible foreign group's
update or deletion returns `403 PolicyNotAuthorized`; tag writes also
return `403`. The recipient can use a shared group as `remote_group_id`
in a rule on its own group, but cannot create rules in the shared group.
For rule creation, the ownership policy check precedes [quota
enforcement](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L481-L512), so an exhausted rule quota does not hide a
`403`.

The embedded rules in a shared group response do not grant standalone
rule access. The separate rule list remains owner-only. Detail and delete
of a rule in a visible foreign group return generic `404 HTTPNotFound`
with `The resource could not be found.`; a nonexistent rule keeps the
ordinary `SecurityGroupRuleNotFound` response.

Only the project that created the RBAC policy, or an administrator, sees
it. A non-administrator creating a policy on another project's group gets `400 InvalidInput`, even when the group is
otherwise hidden, because the native ownership callback uses an elevated
lookup. Missing groups also return callback-derived `400 InvalidInput`.
SandStack preserves the inner diagnostic and omits callback hashes.
Unknown actions return `400 InvalidActionForType`, with the valid tuple
`('access_as_shared',)`. Non-administrator wildcard targets and
`access_as_external` still return `403` before model action validation.
No target-project existence check is added beyond the UUID validation.

An `admin` token may also create or move a policy on a group it does not
own, and may target `*`. `shared` is read-only here, and SandStack
advertises [`security-groups-shared-filtering`](network-extensions.md#list-extensions)
for its filter. Nova's server create and security group actions take a shared
group by ID. See [Change a server's security
groups](compute-servers.md#change-a-servers-security-groups).

## Source and verification

The baseline is Neutron `be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c`
and neutron-lib `cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e`:

- [Security-group RBAC objects and port dependencies](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/objects/securitygroup.py).
- [RBAC ownership and revocation callbacks](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/objects/rbac_db.py).
- [Security-group policy boundaries](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/security_group.py).
- [RBAC security-group extension](https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/rbac_security_groups.py).
- [Caller-relative shared-filter selection](https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/db/model_query.py#L253-L288).
- [Read-only shared filtering](https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/security_groups_shared_filtering.py).

Gophercloud and HTTP tests exercise sharing, target reads and attachment,
blocked revocation, detachment and loss of access. Application checks
cover typed RBAC boundaries, quota ownership, cascade deletion, unchanged
group revisions, wildcard alternatives, and owner-only Nova queries.
These checks use SandStack with source-backed expectations, without a
reference OpenStack deployment observation.
