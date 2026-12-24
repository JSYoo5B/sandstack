# Reset the sandbox

Reset returns a running sandbox to its starting fixture state so the next
test case can use the same endpoint. It invalidates all issued Identity
tokens and restores the original fixture values, timestamps, and
[primary fixture password](identity-passwords.md). It also removes
[application credentials](identity-application-credentials.md),
[EC2 credentials](identity-ec2-credentials.md),
[uploaded volume images](volume-upload-image.md),
[Nova servers](compute-servers.md), [Nova flavors](compute-flavors.md),
Nova key pairs,
[host aggregates](compute-aggregates.md),
[server groups](compute-server-groups.md), Glance image members,
networks, subnets, subnet pools, address scopes, ports, routers,
[Networking flavors and service profiles](network-flavors.md), volumes, volume snapshots, volume
backups, and volume transfers created by clients, including pending
backup creations and restores, and
[Block Storage user messages](volume-messages.md). It discards every
[project, user, and grant created through the Identity API](identity.md#additional-identities)
and reruns the [Identity bootstrap](identity.md#bootstrap), which restores
the bootstrap resources and the primary fixture with their fixed IDs. Reset also restores a deleted fixture server and deleted seed flavors with
empty access lists and extra specs, stops holding
server builds, [server actions](compute-actions.md#hold-server-actions),
[server snapshots](compute-snapshots.md), and
[image imports](image-import.md#hold-an-import), removes
[share fixtures](share-fixtures.md) and
[load balancers with their quotas and held operations](load-balancer.md),
everything that the [DNS](dns.md) and [Key Manager](key-manager.md) services
store with their held changes and orders, what clients changed in
[Placement](placement.md), every [Bare Metal](bare-metal.md) resource, and clears volume attachments, server locks,
[server action history](compute-actions.md) except the fixture `create`
record, replaced [console output](compute-console.md), remote console tokens, service faults,
stale detail snapshots, [Nova quota limits](compute-quotas.md#reset),
[Networking quota overrides](network-quotas.md#exercise-network-quota-exhaustion),
pending [network](network-list-fault.md), [subnet](subnet-list-fault.md),
[port](port-list-fault.md), [image](image-list-fault.md), and
[volume](volume-list-fault.md) list failures, and the [request journal](requests.md).

```sh
curl --fail -X POST -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  http://127.0.0.1:8080/_sandstack/reset
```

The server returns `204` after the reset. The reset waits for in-flight
stateful requests to finish, and subsequent requests see the restored
fixtures. A request counts as in flight once SandStack has received its
body, so a slow client does not delay reset; its request runs afterwards
against the restored fixtures. SandStack sends a response after the request
has finished, so a client that reads slowly does not delay reset either.
Authenticate again with the same fixture credentials. Repeating
reset restores the same fixtures and invalidates any tokens issued since the
previous reset.
