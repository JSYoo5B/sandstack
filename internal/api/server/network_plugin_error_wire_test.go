package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py
func TestNeutronSubnetPluginErrorsWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	create := func(attributes string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, subnetsPath,
			`{"subnet":{"network_id":"`+networkID+`","ip_version":4,`+attributes+`}}`, token)
	}

	for _, test := range []struct {
		attributes, kind, message string
		status                    int
	}{
		{
			`"cidr":"10.0.0.0/24","gateway_ip":"10.0.0.255"`, "InvalidInput",
			"Invalid input for operation: Gateway is not valid on subnet.", http.StatusBadRequest,
		},
		{
			`"cidr":"0.0.0.0/0","enable_dhcp":false`, "InvalidInput",
			"Invalid input for operation: 0 is not allowed as CIDR prefix length.", http.StatusBadRequest,
		},
		{
			`"cidr":"10.0.0.0/24","allocation_pools":[{"start":"10.0.0.9","end":"10.0.0.2"}]`, "InvalidAllocationPool",
			"The allocation pool {'start': '10.0.0.9', 'end': '10.0.0.2'} is not valid.", http.StatusBadRequest,
		},
		{
			`"cidr":"10.0.0.0/24","allocation_pools":[{"start":"10.0.1.2","end":"10.0.1.9"}]`,
			"OutOfBoundsAllocationPool",
			"The allocation pool 10.0.1.2-10.0.1.9 spans beyond the subnet cidr 10.0.0.0/24.", http.StatusBadRequest,
		},
		{
			`"cidr":"10.0.0.0/24","allocation_pools":[` +
				`{"start":"10.0.0.20","end":"10.0.0.29"},{"start":"10.0.0.2","end":"10.0.0.25"}]`,
			"OverlappingAllocationPools",
			"Found overlapping allocation pools: 10.0.0.20-10.0.0.29 10.0.0.2-10.0.0.25 for subnet 10.0.0.0/24.",
			http.StatusConflict,
		},
		{
			`"cidr":"10.0.0.0/24","allocation_pools":[{"start":"10.0.0.1","end":"10.0.0.9"}]`,
			"GatewayConflictWithAllocationPools",
			"Gateway ip 10.0.0.1 conflicts with allocation pool 10.0.0.1-10.0.0.9.", http.StatusConflict,
		},
		{
			`"cidr":"10.0.0.0/24","dns_nameservers":["192.0.2.1","192.0.2.2","192.0.2.3","192.0.2.4",` +
				`"192.0.2.5","192.0.2.6"]`, "DNSNameServersExhausted",
			"Unable to complete operation for new subnet. The number of DNS nameservers exceeds the limit 5.",
			http.StatusBadRequest,
		},
	} {
		status, body := create(test.attributes)

		assert.Equal(t, test.status, status, test.attributes)
		assert.JSONEq(t, neutronError(test.kind, test.message), string(body), test.attributes)
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L362-L390
func TestNeutronNetworkSharingUpdateWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"lent"}}`, owner.Token())
	path := networksPath + "/" + networkID

	status, body := networkPolicySend(t, instance, http.MethodPut, path, `{"network":{"shared":true}}`, owner.Token())
	require.Equal(t, http.StatusForbidden, status, "%s", body)

	status, body = networkPolicySend(t, instance, http.MethodPut, path, `{"network":{"shared":true}}`, admin)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"shared":true`)

	portID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`"}}`, admin)
	status, body = networkPolicySend(t, instance, http.MethodPut, path, `{"network":{"shared":false}}`, admin)
	require.Equal(t, http.StatusConflict, status, "%s", body)
	assert.JSONEq(t, neutronError("InvalidSharedSetting",
		"Unable to reconfigure sharing settings for network lent. Multiple projects are using it."), string(body))

	status, body = networkPolicySend(t, instance, http.MethodDelete, networkPath+"/v2.0/ports/"+portID, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	owner.SetToken(admin)
	service, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	shared := false
	updated, err := networks.Update(t.Context(), service, networkID, networks.UpdateOpts{Shared: &shared}).Extract()
	require.NoError(t, err)
	assert.False(t, updated.Shared)
}
