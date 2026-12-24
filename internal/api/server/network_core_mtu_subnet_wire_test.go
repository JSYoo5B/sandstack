package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/mtu"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L848-L866
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L1001-L1008
func TestSubnetCreateChecksNetworkMTUWire(t *testing.T) {
	for _, test := range []struct {
		name, mtu, subnet, minimum string
	}{
		{"IPv4 below 68", "67", `"cidr":"10.42.0.0/24","ip_version":4`, "68"},
		{"IPv6 below 68", "67", `"cidr":"2001:db8:42::/64","ip_version":6`, "68"},
		{"IPv6 below 1280", "1279", `"cidr":"2001:db8:42::/64","ip_version":6`, "1280"},
		{"IPv4 at 68", "68", `"cidr":"10.42.0.0/24","ip_version":4`, ""},
		{"IPv6 at 1280", "1280", `"cidr":"2001:db8:42::/64","ip_version":6`, ""},
		{"MTU check before pool lookup", "67",
			`"subnetpool_id":"11111111-1111-4111-8111-111111111111","ip_version":4`, "68"},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := startServer(t, "")
			owner := authenticate(t, instance).Token()
			networkID := createPolicyNetworkResource(t, instance, networksPath,
				`{"network":{"mtu":`+test.mtu+`}}`, owner)

			status, body := networkPolicySend(t, instance, http.MethodPost, networkPolicySubnetsPath,
				`{"subnet":{"network_id":"`+networkID+`",`+test.subnet+`}}`, owner)

			if test.minimum == "" {
				assert.Equal(t, http.StatusCreated, status, "%s", body)
				return
			}
			assert.Equal(t, http.StatusConflict, status)
			assert.JSONEq(t, neutronErrorBody("NetworkMTUSubnetConflict",
				"MTU of "+networkID+" is not valid, subnet requires a minimum of "+test.minimum), string(body))
		})
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L564-L584
func TestNetworkMTUUpdateChecksIPv6SubnetsWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance).Token()
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner)
	createPolicyNetworkResource(t, instance, networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+networkID+`","cidr":"2001:db8:42::/64","ip_version":6}}`, owner)
	update := func(mtu string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+networkID,
			`{"network":{"mtu":`+mtu+`}}`, owner)
	}

	lowStatus, low := update("1279")
	veryLowStatus, veryLow := update("67")
	minimumStatus, minimum := update("1280")

	assert.Equal(t, http.StatusConflict, lowStatus)
	assert.JSONEq(t, neutronErrorBody("NetworkMTUSubnetConflict",
		"MTU of "+networkID+" is not valid, subnet requires a minimum of 1280"), string(low))
	assert.Equal(t, http.StatusConflict, veryLowStatus)
	assert.JSONEq(t, neutronErrorBody("NetworkMTUSubnetConflict",
		"MTU of "+networkID+" is not valid, subnet requires a minimum of 68"), string(veryLow))
	assert.Equal(t, http.StatusOK, minimumStatus, "%s", minimum)
}

func TestGophercloudIPv6SubnetNeedsNetworkMTU(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	network, err := networks.Create(t.Context(), client, mtu.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{}, MTU: 1200,
	}).Extract()
	require.NoError(t, err)

	_, ipv4Err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.42.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	_, ipv6Err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "2001:db8:42::/64", IPVersion: gophercloud.IPv6,
	}).Extract()

	require.NoError(t, ipv4Err)
	assert.True(t, gophercloud.ResponseCodeIs(ipv6Err, http.StatusConflict))
}
