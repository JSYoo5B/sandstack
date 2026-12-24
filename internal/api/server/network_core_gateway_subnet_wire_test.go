package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L2196-L2228
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L867-L887
func TestExternalSubnetJoinsRouterGatewaysWire(t *testing.T) {
	for _, test := range []struct {
		name, subnet string
		joins        bool
	}{
		{"new IP version", `"ip_version":6,"cidr":"2001:db8:99::/64"`, true},
		{"automatic addresses",
			`"ip_version":6,"cidr":"2001:db8:99::/64","ipv6_ra_mode":"slaac","ipv6_address_mode":"slaac"`, true},
		{"held IP version", `"ip_version":4,"cidr":"198.51.100.0/24"`, false},
		{"subnet of another service",
			`"ip_version":6,"cidr":"2001:db8:99::/64","service_types":["compute:nova"]`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := startServer(t, "")
			owner := authenticate(t, instance).Token()
			admin := issueAdminToken(t, instance, "").ID
			router := createPolicyNetworkResource(t, instance, routersPath,
				`{"router":{"external_gateway_info":{"network_id":"`+externalNetworkID+`"}}}`, owner)
			before := routerGatewayAddresses(t, func() (int, []byte) {
				return networkPolicySend(t, instance, http.MethodGet, routersPath+"/"+router, "", owner)
			})
			require.Len(t, before, 1)

			subnet := createPolicyNetworkResource(t, instance, subnetsPath,
				`{"subnet":{"network_id":"`+externalNetworkID+`",`+test.subnet+`}}`, admin)

			after := routerGatewayAddresses(t, func() (int, []byte) {
				return networkPolicySend(t, instance, http.MethodGet, routersPath+"/"+router, "", owner)
			})
			if !test.joins {
				assert.Equal(t, before, after)
				return
			}
			require.Len(t, after, 2)
			assert.Equal(t, before[externalSubnetID], after[externalSubnetID])
			assert.Contains(t, after[subnet], "2001:db8:99:")
		})
	}
}

func routerGatewayAddresses(t *testing.T, show func() (int, []byte)) map[string]string {
	t.Helper()
	status, body := show()
	require.Equal(t, http.StatusOK, status, "%s", body)
	var response struct {
		Router struct {
			Gateway struct {
				FixedIPs []struct {
					SubnetID string `json:"subnet_id"`
					Address  string `json:"ip_address"`
				} `json:"external_fixed_ips"`
			} `json:"external_gateway_info"`
		} `json:"router"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	addresses := map[string]string{}
	for _, fixedIP := range response.Router.Gateway.FixedIPs {
		addresses[fixedIP.SubnetID] = fixedIP.Address
	}
	return addresses
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L564-L584
func TestNetworkMTUUpdateChecksVisibleSubnetsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	otherProject := tokenProjectID(t, authenticateSecond(t, instance))
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner)
	createPolicyNetworkResource(t, instance, subnetsPath, `{"subnet":{"network_id":"`+network+
		`","project_id":"`+otherProject+`","ip_version":6,"cidr":"2001:db8:42::/64"}}`, admin)
	update := func(token string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+network,
			`{"network":{"mtu":1279}}`, token)
	}

	adminStatus, adminBody := update(admin)
	ownerStatus, ownerBody := update(owner)

	assert.Equal(t, http.StatusConflict, adminStatus)
	assert.JSONEq(t, neutronErrorBody("NetworkMTUSubnetConflict",
		"MTU of "+network+" is not valid, subnet requires a minimum of 1280"), string(adminBody))
	assert.Equal(t, http.StatusOK, ownerStatus, "%s", ownerBody)
}
