package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/subnetpools"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/subnet_alloc.py#L132-L155
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_pluggable_backend.py#L629-L645
func TestIPv6SubnetPoolGatewayWire(t *testing.T) {
	for _, test := range []struct {
		name, request, gateway, start string
	}{
		{"allocated block", `"ip_version":6`, `"2001:db8:43::1"`, "2001:db8:43::2"},
		{"requested block", `"ip_version":6,"cidr":"2001:db8:43::/64"`, `"2001:db8:43::"`, "2001:db8:43::1"},
		{"no gateway", `"ip_version":6,"gateway_ip":null`, "null", "2001:db8:43::1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := startServer(t, "")
			owner := authenticate(t, instance).Token()
			networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner)
			poolID := createPolicyNetworkResource(t, instance, "/network/v2.0/subnetpools",
				`{"subnetpool":{"name":"pool","prefixes":["2001:db8:43::/48"]}}`, owner)

			status, body := networkPolicySend(t, instance, http.MethodPost, networkPolicySubnetsPath,
				`{"subnet":{"network_id":"`+networkID+`","subnetpool_id":"`+poolID+`",`+test.request+`}}`, owner)

			require.Equal(t, http.StatusCreated, status, "%s", body)
			var created struct {
				Subnet struct {
					CIDR            string          `json:"cidr"`
					Gateway         json.RawMessage `json:"gateway_ip"`
					AllocationPools []struct {
						Start string `json:"start"`
						End   string `json:"end"`
					} `json:"allocation_pools"`
				} `json:"subnet"`
			}
			require.NoError(t, json.Unmarshal(body, &created))
			assert.Equal(t, "2001:db8:43::/64", created.Subnet.CIDR)
			assert.Equal(t, test.gateway, string(created.Subnet.Gateway))
			require.Len(t, created.Subnet.AllocationPools, 1)
			assert.Equal(t, test.start, created.Subnet.AllocationPools[0].Start)
			assert.Equal(t, "2001:db8:43:0:ffff:ffff:ffff:ffff", created.Subnet.AllocationPools[0].End)
		})
	}
}

func TestGophercloudIPv6SubnetPoolGateway(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{}).Extract()
	require.NoError(t, err)
	pool, err := subnetpools.Create(t.Context(), client, subnetpools.CreateOpts{
		Name: "pool", Prefixes: []string{"2001:db8:43::/48"},
	}).Extract()
	require.NoError(t, err)

	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, SubnetPoolID: pool.ID, IPVersion: gophercloud.IPv6,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, "2001:db8:43::1", subnet.GatewayIP)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L751-L754
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/exceptions/__init__.py#L407-L416
func TestSubnetAtFirstIPv4AddressRefusesDHCPWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance).Token()
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner)

	status, body := networkPolicySend(t, instance, http.MethodPost, networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+networkID+`","cidr":"0.0.0.0/24","ip_version":4}}`, owner)

	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, neutronErrorBody("InvalidInput", "Invalid input for operation: "+
		"First IP '0.0.0.0' of network is not supported if enable_dhcp is True.."), string(body))
}
