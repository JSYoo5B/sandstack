package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/common/_constants.py#L85-L87
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L586-L617
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L1151-L1190
func TestAutoDeletePortOwnersDoNotBlockDeletionWire(t *testing.T) {
	for _, owner := range []string{"network:dhcp", "network:distributed", "network:floatingip_agent_gateway"} {
		t.Run(owner, func(t *testing.T) {
			instance := startServer(t, "")
			admin := issueAdminToken(t, instance, "").ID
			networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, admin)
			subnetID := createPolicyNetworkResource(t, instance, networkPolicySubnetsPath,
				`{"subnet":{"network_id":"`+networkID+`","cidr":"10.41.0.0/24","ip_version":4}}`, admin)
			portID := createPolicyNetworkResource(t, instance, "/network/v2.0/ports",
				`{"port":{"network_id":"`+networkID+`","device_owner":"`+owner+`"}}`, admin)

			subnetStatus, subnetBody := networkPolicySend(t, instance, http.MethodDelete,
				networkPolicySubnetsPath+"/"+subnetID, "", admin)
			portStatus, portBody := networkPolicySend(t, instance, http.MethodGet,
				"/network/v2.0/ports/"+portID, "", admin)
			networkStatus, networkBody := networkPolicySend(t, instance, http.MethodDelete,
				networksPath+"/"+networkID, "", admin)
			goneStatus, _ := networkPolicySend(t, instance, http.MethodGet, "/network/v2.0/ports/"+portID, "", admin)

			require.Equal(t, http.StatusNoContent, subnetStatus, "%s", subnetBody)
			require.Equal(t, http.StatusOK, portStatus, "%s", portBody)
			var shown struct {
				Port struct {
					FixedIPs []any `json:"fixed_ips"`
				} `json:"port"`
			}
			require.NoError(t, json.Unmarshal(portBody, &shown))
			assert.Empty(t, shown.Port.FixedIPs)
			assert.Equal(t, http.StatusNoContent, networkStatus, "%s", networkBody)
			assert.Equal(t, http.StatusNotFound, goneStatus)
		})
	}
}

func TestNetworkInUseNamesOnlyUserPortsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, admin)
	subnetID := createPolicyNetworkResource(t, instance, networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+networkID+`","cidr":"10.41.0.0/24","ip_version":4}}`, admin)
	dhcpID := createPolicyNetworkResource(t, instance, "/network/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`","device_owner":"network:dhcp"}}`, admin)
	userID := createPolicyNetworkResource(t, instance, "/network/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`"}}`, admin)

	networkStatus, networkBody := networkPolicySend(t, instance, http.MethodDelete,
		networksPath+"/"+networkID, "", admin)
	subnetStatus, subnetBody := networkPolicySend(t, instance, http.MethodDelete,
		networkPolicySubnetsPath+"/"+subnetID, "", admin)
	dhcpStatus, dhcpBody := networkPolicySend(t, instance, http.MethodGet, "/network/v2.0/ports/"+dhcpID, "", admin)

	assert.Equal(t, http.StatusConflict, networkStatus)
	assert.JSONEq(t, neutronErrorBody("NetworkInUse", "Unable to complete operation on network "+networkID+
		". There are one or more ports still in use on the network, id for these ports is: "+userID+"."),
		string(networkBody))
	assert.Equal(t, http.StatusConflict, subnetStatus)
	assert.JSONEq(t, neutronErrorBody("SubnetInUse", "Unable to complete operation on subnet "+subnetID+
		": One or more ports have an IP allocation from this subnet."), string(subnetBody))
	assert.Equal(t, http.StatusOK, dhcpStatus, "%s", dhcpBody)
	assert.Contains(t, string(dhcpBody), subnetID)
}

func TestGophercloudDeletesNetworkHoldingDHCPPort(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	client.ProviderClient.SetToken(issueAdminToken(t, instance, "").ID)
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{}).Extract()
	require.NoError(t, err)
	_, err = subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.41.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	port, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: network.ID, DeviceOwner: "network:dhcp",
	}).Extract()
	require.NoError(t, err)

	deleteErr := networks.Delete(t.Context(), client, network.ID).ExtractErr()
	_, portErr := ports.Get(t.Context(), client, port.ID).Extract()

	require.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(portErr, http.StatusNotFound))
}
