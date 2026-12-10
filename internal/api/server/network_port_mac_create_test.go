package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type customMACNetwork struct {
	network *networks.Network
	subnet  *subnets.Subnet
}

func createCustomMACNetwork(t *testing.T, client *gophercloud.ServiceClient) customMACNetwork {
	t.Helper()
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "custom MAC parent"}).Extract()
	require.NoError(t, err)
	disabled := false
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "198.18.99.0/29", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	return customMACNetwork{network: network, subnet: subnet}
}

// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/db_base_plugin_v2.py#L1549-L1559
// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/exceptions/__init__.py#L295-L306
func TestGophercloudCreatesCanonicalMACPortsAndReusesReleasedLease(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	firstNetwork, otherNetwork := createCustomMACNetwork(t, client), createCustomMACNetwork(t, client)
	projectID := tokenProjectID(t, provider)
	baseline, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	const assignedMAC = "02:aa:bb:cc:dd:01"
	first, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: firstNetwork.network.ID, Name: "custom MAC and address pair", Description: "preserved%2F+ metadata",
		MACAddress:          assignedMAC,
		FixedIPs:            []ports.IP{{SubnetID: firstNetwork.subnet.ID, IPAddress: "198.18.99.2"}},
		AllowedAddressPairs: []ports.AddressPair{{IPAddress: "192.0.2.7"}},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, assignedMAC, first.MACAddress)
	assert.Equal(t, []ports.AddressPair{{IPAddress: "192.0.2.7", MACAddress: assignedMAC}}, first.AllowedAddressPairs)
	read, err := ports.Get(t.Context(), client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, read)
	beforeDuplicate, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	duplicateIP := ports.IP{SubnetID: firstNetwork.subnet.ID, IPAddress: "198.18.99.3"}
	_, err = ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: firstNetwork.network.ID, MACAddress: assignedMAC, FixedIPs: []ports.IP{duplicateIP},
	}).Extract()
	require.Error(t, err)
	var collision gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &collision)
	require.Equal(t, http.StatusConflict, collision.Actual)
	requireJSON(t, collision.ResponseHeader)
	assertPortNeutronError(t, collision.Body, "MacAddressInUse")
	afterDuplicate, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, beforeDuplicate, afterDuplicate)
	read, err = ports.Get(t.Context(), client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, read)
	// The failed duplicate must not reserve the free fixed IP from its request.
	distinct, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: firstNetwork.network.ID, MACAddress: "02:aa:bb:cc:dd:02", FixedIPs: []ports.IP{duplicateIP},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []ports.IP{duplicateIP}, distinct.FixedIPs)
	sameMACOtherNetwork, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: otherNetwork.network.ID, MACAddress: assignedMAC,
		FixedIPs: []ports.IP{{SubnetID: otherNetwork.subnet.ID, IPAddress: "198.18.99.2"}},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, assignedMAC, sameMACOtherNetwork.MACAddress)
	pages, err := ports.List(client, ports.ListOpts{MACAddress: assignedMAC, ProjectID: projectID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.ElementsMatch(t, []ports.Port{*first, *sameMACOtherNetwork}, listed)
	require.NoError(t, ports.Delete(t.Context(), client, first.ID).ExtractErr())
	reused, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: firstNetwork.network.ID, MACAddress: assignedMAC, FixedIPs: first.FixedIPs,
	}).Extract()
	require.NoError(t, err)
	assert.NotEqual(t, first.ID, reused.ID)
	assert.Equal(t, assignedMAC, reused.MACAddress)
	assert.Equal(t, first.FixedIPs, reused.FixedIPs)
	assert.Empty(t, reused.AllowedAddressPairs)
	for _, value := range []*ports.Port{distinct, sameMACOtherNetwork, reused} {
		current, err := ports.Get(t.Context(), client, value.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, value, current)
		require.NoError(t, ports.Delete(t.Context(), client, value.ID).ExtractErr())
	}
	final, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
}

// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/port.py#L158-L174
func TestGophercloudSharedNetworkRecipientCannotChoosePortMAC(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	owner, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	target, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	resource := createCustomMACNetwork(t, owner)
	targetProject := tokenProjectID(t, secondary)
	policy, err := rbacpolicies.Create(t.Context(), owner, rbacpolicies.CreateOpts{
		ObjectType: "network", ObjectID: resource.network.ID,
		TargetTenant: targetProject, Action: rbacpolicies.ActionAccessShared,
	}).Extract()
	require.NoError(t, err)
	shared, err := networks.Get(t.Context(), target, resource.network.ID).Extract()
	require.NoError(t, err)
	require.True(t, shared.Shared)
	generated, err := ports.Create(t.Context(), target, ports.CreateOpts{
		NetworkID: resource.network.ID, Name: "recipient owns this port",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, targetProject, generated.ProjectID)
	assertLocalUnicastMAC(t, generated.MACAddress)
	baseline, err := quotas.GetDetail(t.Context(), target, targetProject).Extract()
	require.NoError(t, err)
	_, err = ports.Create(t.Context(), target, ports.CreateOpts{
		NetworkID: resource.network.ID, Name: "explicit MAC denied", MACAddress: "02:ab:bc:cd:de:01",
	}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	preserved, err := ports.Get(t.Context(), target, generated.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, generated, preserved)
	after, err := quotas.GetDetail(t.Context(), target, targetProject).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, after)
	second, err := ports.Create(t.Context(), target, ports.CreateOpts{NetworkID: resource.network.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, targetProject, second.ProjectID)
	assertLocalUnicastMAC(t, second.MACAddress)
	assert.NotEqual(t, generated.MACAddress, second.MACAddress)
	require.NoError(t, ports.Delete(t.Context(), target, generated.ID).ExtractErr())
	require.NoError(t, ports.Delete(t.Context(), target, second.ID).ExtractErr())
	require.NoError(t, rbacpolicies.Delete(t.Context(), owner, policy.ID).ExtractErr())
}
