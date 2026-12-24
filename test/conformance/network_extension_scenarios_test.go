package conformance

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/addressscopes"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/portforwarding"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/addressgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/subnetpools"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/trunk_details"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/trunks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkTrunks(t *testing.T, env *Env) {
	client := env.Primary().Network()
	env.RequireNetworkExtension(client, "trunk")
	ctx := env.Ctx()
	network, _ := createNetworkWithSubnet(t, env, client)
	parent := createPort(t, env, client, network.ID, "parent")
	first := createPort(t, env, client, network.ID, "subport-a")
	second := createPort(t, env, client, network.ID, "subport-b")
	firstSubport := trunks.Subport{PortID: first.ID, SegmentationType: "vlan", SegmentationID: 100}
	secondSubport := trunks.Subport{PortID: second.ID, SegmentationType: "vlan", SegmentationID: 200}

	trunk, err := trunks.Create(ctx, client, trunks.CreateOpts{
		Name: env.Name("trunk"), PortID: parent.ID, Subports: []trunks.Subport{firstSubport},
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("trunk "+trunk.ID, func(ctx context.Context) error {
		return trunks.Delete(ctx, client, trunk.ID).ExtractErr()
	})

	assert.Equal(t, parent.ID, trunk.PortID)
	assert.Equal(t, []trunks.Subport{firstSubport}, trunk.Subports)

	pages, err := trunks.List(client, trunks.ListOpts{PortID: parent.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := trunks.ExtractTrunks(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, trunk.ID, listed[0].ID)

	_, err = trunks.AddSubports(ctx, client, trunk.ID, trunks.AddSubportsOpts{
		Subports: []trunks.Subport{{PortID: second.ID, SegmentationType: "vlan", SegmentationID: 100}},
	}).Extract()

	assertStatusCode(t, err, http.StatusConflict)

	_, err = trunks.AddSubports(ctx, client, trunk.ID, trunks.AddSubportsOpts{
		Subports: []trunks.Subport{secondSubport},
	}).Extract()
	require.NoError(t, err)
	subports, err := trunks.GetSubports(ctx, client, trunk.ID).Extract()
	require.NoError(t, err)

	assert.ElementsMatch(t, []trunks.Subport{firstSubport, secondSubport}, subports)

	var detailed struct {
		ports.Port
		trunk_details.TrunkDetailsExt
	}
	require.NoError(t, ports.Get(ctx, client, parent.ID).ExtractInto(&detailed))

	assert.Equal(t, trunk.ID, detailed.TrunkID)
	assert.Len(t, detailed.SubPorts, 2)

	_, err = trunks.Create(ctx, client, trunks.CreateOpts{
		Name: env.Name("second-trunk"), PortID: parent.ID, Subports: []trunks.Subport{},
	}).Extract()

	assertStatusCode(t, err, http.StatusConflict)
	assertStatusCode(t, ports.Delete(ctx, client, parent.ID).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, ports.Delete(ctx, client, first.ID).ExtractErr(), http.StatusConflict)

	_, err = trunks.RemoveSubports(ctx, client, trunk.ID, trunks.RemoveSubportsOpts{
		Subports: []trunks.RemoveSubport{{PortID: first.ID}},
	}).Extract()
	require.NoError(t, err)
	description := "renamed trunk"
	updated, err := trunks.Update(ctx, client, trunk.ID, trunks.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)

	assert.Equal(t, description, updated.Description)
	assert.Equal(t, []trunks.Subport{secondSubport}, updated.Subports)

	require.NoError(t, trunks.Delete(ctx, client, trunk.ID).ExtractErr())
	_, err = trunks.Get(ctx, client, trunk.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
	require.NoError(t, ports.Delete(ctx, client, parent.ID).ExtractErr())
}

func networkPortForwarding(t *testing.T, env *Env) {
	client := env.Primary().Network()
	env.RequireNetworkExtension(client, "floating-ip-port-forwarding")
	ctx := env.Ctx()
	externalID := aliasedExternalNetwork(t, env, client)
	network, subnet := createNetworkWithSubnet(t, env, client)
	router := createRouter(t, env, client, &routers.GatewayInfo{NetworkID: externalID})
	addRouterSubnet(t, env, client, router.ID, subnet.ID)
	port := createPort(t, env, client, network.ID, "port")
	floatingIP, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: externalID, Description: "conformance port forwarding",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("floating IP "+floatingIP.ID, func(ctx context.Context) error {
		return floatingips.Delete(ctx, client, floatingIP.ID).ExtractErr()
	})

	entry, err := portforwarding.Create(ctx, client, floatingIP.ID, portforwarding.CreateOpts{
		InternalPortID:    port.ID,
		InternalIPAddress: port.FixedIPs[0].IPAddress,
		InternalPort:      22,
		ExternalPort:      2222,
		Protocol:          "tcp",
		Description:       "ssh",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("port forwarding "+entry.ID, func(ctx context.Context) error {
		return portforwarding.Delete(ctx, client, floatingIP.ID, entry.ID).ExtractErr()
	})

	assert.Equal(t, 2222, entry.ExternalPort)
	assert.Equal(t, 22, entry.InternalPort)

	pages, err := portforwarding.List(client, portforwarding.ListOpts{Protocol: "tcp"}, floatingIP.ID).AllPages(ctx)
	require.NoError(t, err)
	listed, err := portforwarding.ExtractPortForwardings(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, entry.ID, listed[0].ID)

	forwarding, err := floatingips.Get(ctx, client, floatingIP.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, router.ID, forwarding.RouterID)
	assert.Empty(t, forwarding.PortID)

	_, err = portforwarding.Create(ctx, client, floatingIP.ID, portforwarding.CreateOpts{
		InternalPortID:    port.ID,
		InternalIPAddress: port.FixedIPs[0].IPAddress,
		InternalPort:      80,
		ExternalPort:      2222,
		Protocol:          "tcp",
	}).Extract()

	assertStatusCode(t, err, http.StatusBadRequest)

	_, err = floatingips.Update(ctx, client, floatingIP.ID, floatingips.UpdateOpts{PortID: &port.ID}).Extract()

	assertStatusCode(t, err, http.StatusConflict)

	updated, err := portforwarding.Update(ctx, client, floatingIP.ID, entry.ID, portforwarding.UpdateOpts{
		ExternalPort: 2200,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, 2200, updated.ExternalPort)

	fetched, err := portforwarding.Get(ctx, client, floatingIP.ID, entry.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, 2200, fetched.ExternalPort)
	assert.Equal(t, "ssh", fetched.Description)

	require.NoError(t, portforwarding.Delete(ctx, client, floatingIP.ID, entry.ID).ExtractErr())
	_, err = portforwarding.Get(ctx, client, floatingIP.ID, entry.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)

	released, err := floatingips.Get(ctx, client, floatingIP.ID).Extract()
	require.NoError(t, err)

	assert.Empty(t, released.RouterID)
}

func networkSubnetPools(t *testing.T, env *Env) {
	client := env.Primary().Network()
	ctx := env.Ctx()
	scope, err := addressscopes.Create(ctx, client, addressscopes.CreateOpts{
		Name: env.Name("scope"), IPVersion: 4,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("address scope "+scope.ID, func(ctx context.Context) error {
		return addressscopes.Delete(ctx, client, scope.ID).ExtractErr()
	})
	pool, err := subnetpools.Create(ctx, client, subnetpools.CreateOpts{
		Name:             env.Name("pool"),
		Prefixes:         []string{"198.51.100.0/24"},
		DefaultPrefixLen: 26,
		MinPrefixLen:     25,
		MaxPrefixLen:     28,
		AddressScopeID:   scope.ID,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("subnet pool "+pool.ID, func(ctx context.Context) error {
		return subnetpools.Delete(ctx, client, pool.ID).ExtractErr()
	})

	assert.Equal(t, 26, pool.DefaultPrefixLen)
	assert.Equal(t, 4, pool.IPversion)

	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: env.Name("network")}).Extract()
	require.NoError(t, err)
	env.Cleanup("network "+network.ID, func(ctx context.Context) error {
		return networks.Delete(ctx, client, network.ID).ExtractErr()
	})
	allocated, err := subnets.Create(ctx, client, subnets.CreateOpts{
		Name: env.Name("subnet"), NetworkID: network.ID, IPVersion: gophercloud.IPv4, SubnetPoolID: pool.ID,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("subnet "+allocated.ID, func(ctx context.Context) error {
		return subnets.Delete(ctx, client, allocated.ID).ExtractErr()
	})

	assert.Equal(t, "198.51.100.0/26", allocated.CIDR)
	assert.Equal(t, pool.ID, allocated.SubnetPoolID)

	_, err = subnets.Create(ctx, client, subnets.CreateOpts{
		Name: env.Name("too-small"), NetworkID: network.ID, IPVersion: gophercloud.IPv4,
		SubnetPoolID: pool.ID, Prefixlen: 30,
	}).Extract()

	assertStatusCode(t, err, http.StatusBadRequest)
	assertStatusCode(t, subnetpools.Delete(ctx, client, pool.ID).ExtractErr(), http.StatusBadRequest)
	assertStatusCode(t, addressscopes.Delete(ctx, client, scope.ID).ExtractErr(), http.StatusConflict)

	prefixes, err := subnetpools.AddPrefixes(ctx, client, pool.ID, subnetpools.PrefixesOpsOpts{
		Prefixes: []string{"203.0.113.0/24"},
	}).Extract()
	require.NoError(t, err)

	assert.ElementsMatch(t, []string{"198.51.100.0/24", "203.0.113.0/24"}, prefixes)

	prefixes, err = subnetpools.RemovePrefixes(ctx, client, pool.ID, subnetpools.PrefixesOpsOpts{
		Prefixes: []string{"203.0.113.0/24"},
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, []string{"198.51.100.0/24"}, prefixes)

	description := "conformance pool"
	updated, err := subnetpools.Update(ctx, client, pool.ID, subnetpools.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)

	assert.Equal(t, description, updated.Description)

	pages, err := subnetpools.List(client, subnetpools.ListOpts{Name: env.Name("pool")}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := subnetpools.ExtractSubnetPools(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, scope.ID, listed[0].AddressScopeID)

	require.NoError(t, subnets.Delete(ctx, client, allocated.ID).ExtractErr())
	require.NoError(t, subnetpools.Delete(ctx, client, pool.ID).ExtractErr())
	_, err = subnetpools.Get(ctx, client, pool.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}

func networkAddressGroups(t *testing.T, env *Env) {
	client := env.Primary().Network()
	ctx := env.Ctx()
	group, err := addressgroups.Create(ctx, client, addressgroups.CreateOpts{
		Name: env.Name("addresses"), Addresses: []string{"192.0.2.0/28", "198.51.100.7/32"},
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("address group "+group.ID, func(ctx context.Context) error {
		return addressgroups.Delete(ctx, client, group.ID).ExtractErr()
	})

	assert.ElementsMatch(t, []string{"192.0.2.0/28", "198.51.100.7/32"}, group.Addresses)

	added, err := addressgroups.AddAddresses(ctx, client, group.ID, addressgroups.UpdateAddressesOpts{
		Addresses: []string{"203.0.113.0/24"},
	}).Extract()
	require.NoError(t, err)

	assert.Contains(t, added.Addresses, "203.0.113.0/24")

	_, err = addressgroups.AddAddresses(ctx, client, group.ID, addressgroups.UpdateAddressesOpts{
		Addresses: []string{"203.0.113.0/24"},
	}).Extract()

	assertStatusCode(t, err, http.StatusBadRequest)

	removed, err := addressgroups.RemoveAddresses(ctx, client, group.ID, addressgroups.UpdateAddressesOpts{
		Addresses: []string{"198.51.100.7/32"},
	}).Extract()
	require.NoError(t, err)

	assert.ElementsMatch(t, []string{"192.0.2.0/28", "203.0.113.0/24"}, removed.Addresses)

	securityGroup := createSecurityGroup(t, env, client, "group")
	rule, err := rules.Create(ctx, client, rules.CreateOpts{
		SecGroupID:           securityGroup.ID,
		Direction:            rules.DirIngress,
		EtherType:            rules.EtherType4,
		Protocol:             rules.ProtocolTCP,
		PortRangeMin:         443,
		PortRangeMax:         443,
		RemoteAddressGroupID: group.ID,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, group.ID, rule.RemoteAddressGroupID)
	assertStatusCode(t, addressgroups.Delete(ctx, client, group.ID).ExtractErr(), http.StatusConflict)

	require.NoError(t, rules.Delete(ctx, client, rule.ID).ExtractErr())
	description := "conformance addresses"
	updated, err := addressgroups.Update(ctx, client, group.ID, addressgroups.UpdateOpts{
		Description: &description,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, description, updated.Description)

	pages, err := addressgroups.List(client, addressgroups.ListOpts{Name: env.Name("addresses")}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := addressgroups.ExtractGroups(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, group.ID, listed[0].ID)

	require.NoError(t, addressgroups.Delete(ctx, client, group.ID).ExtractErr())
	_, err = addressgroups.Get(ctx, client, group.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}

func networkSharing(t *testing.T, env *Env) {
	alt := env.Alt()
	target := alt.Network()
	owner := env.Primary().Network()
	ctx := env.Ctx()
	network, subnet := createNetworkWithSubnet(t, env, owner)

	assertStatusCode(t, networks.Get(ctx, target, network.ID).Err, http.StatusNotFound)

	policy, err := rbacpolicies.Create(ctx, owner, rbacpolicies.CreateOpts{
		Action:       rbacpolicies.ActionAccessShared,
		ObjectType:   "network",
		ObjectID:     network.ID,
		TargetTenant: alt.ProjectID(),
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("RBAC policy "+policy.ID, func(ctx context.Context) error {
		return rbacpolicies.Delete(ctx, owner, policy.ID).ExtractErr()
	})

	assert.Equal(t, alt.ProjectID(), policy.TargetTenant)

	pages, err := rbacpolicies.List(owner, rbacpolicies.ListOpts{ObjectID: network.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := rbacpolicies.ExtractRBACPolicies(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, policy.ID, listed[0].ID)

	shared, err := networks.Get(ctx, target, network.ID).Extract()
	require.NoError(t, err)

	assert.True(t, shared.Shared)

	visible, err := subnets.Get(ctx, target, subnet.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, subnet.CIDR, visible.CIDR)

	_, err = rbacpolicies.Get(ctx, target, policy.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
	assertStatusCode(t, networks.Delete(ctx, target, network.ID).ExtractErr(), http.StatusForbidden)

	port := createPort(t, env, target, network.ID, "tenant-port")

	assert.Equal(t, alt.ProjectID(), port.ProjectID)
	assertStatusCode(t, rbacpolicies.Delete(ctx, owner, policy.ID).ExtractErr(), http.StatusConflict)

	require.NoError(t, ports.Delete(ctx, target, port.ID).ExtractErr())
	require.NoError(t, rbacpolicies.Delete(ctx, owner, policy.ID).ExtractErr())

	assertStatusCode(t, networks.Get(ctx, target, network.ID).Err, http.StatusNotFound)
}

func aliasedExternalNetwork(t *testing.T, env *Env, client *gophercloud.ServiceClient) string {
	t.Helper()
	var externalID string
	var externalSubnets []subnets.Subnet
	env.Quietly(func() {
		externalID = externalNetwork(t, env, client)
		pages, err := subnets.List(client, subnets.ListOpts{NetworkID: externalID}).AllPages(env.Ctx())
		require.NoError(t, err)
		externalSubnets, err = subnets.ExtractSubnets(pages)
		require.NoError(t, err)
	})
	env.Alias(externalID, "external-network")
	for _, subnet := range externalSubnets {
		env.Alias(subnet.ID, fmt.Sprintf("external-subnet-v%d", subnet.IPVersion))
	}
	return externalID
}

func addRouterSubnet(t *testing.T, env *Env, client *gophercloud.ServiceClient, routerID, subnetID string) {
	t.Helper()
	_, err := routers.AddInterface(env.Ctx(), client, routerID, routers.AddInterfaceOpts{SubnetID: subnetID}).Extract()
	require.NoError(t, err)
	env.Cleanup("router interface on "+subnetID, func(ctx context.Context) error {
		return routers.RemoveInterface(ctx, client, routerID, routers.RemoveInterfaceOpts{SubnetID: subnetID}).Err
	})
}
