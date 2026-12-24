package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_backend_mixin.py#L484-L553
func TestPortUpdateLeavesAnAutomaticSubnet(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance).Token()
	root := networkPath + "/v2.0/"
	network := createPolicyNetworkResource(t, instance, root+"networks", `{"network":{}}`, owner)
	ipv4 := createPolicyNetworkResource(t, instance, root+"subnets",
		`{"subnet":{"network_id":"`+network+`","cidr":"192.0.2.0/24","ip_version":4}}`, owner)
	automatic := createPolicyNetworkResource(t, instance, root+"subnets",
		`{"subnet":{"network_id":"`+network+`","cidr":"2001:db8::/64","ip_version":6,`+
			`"ipv6_ra_mode":"slaac","ipv6_address_mode":"slaac"}}`, owner)
	port := root + "ports/" + createPolicyNetworkResource(t, instance, root+"ports",
		`{"port":{"network_id":"`+network+`"}}`, owner)
	update := func(t *testing.T, fixedIPs string) []string {
		t.Helper()
		status, body := networkPolicySend(t, instance, http.MethodPut, port,
			`{"port":{"fixed_ips":`+fixedIPs+`}}`, owner)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var updated struct {
			Port struct {
				FixedIPs []struct {
					SubnetID string `json:"subnet_id"`
				} `json:"fixed_ips"`
			} `json:"port"`
		}
		require.NoError(t, json.Unmarshal(body, &updated))
		subnets := make([]string, len(updated.Port.FixedIPs))
		for i, fixedIP := range updated.Port.FixedIPs {
			subnets[i] = fixedIP.SubnetID
		}
		return subnets
	}
	keep := `[{"subnet_id":"` + ipv4 + `"},{"subnet_id":"` + automatic + `","delete_subnet":`

	assert.ElementsMatch(t, []string{ipv4, automatic}, update(t, keep+`false}]`))
	assert.Equal(t, []string{ipv4}, update(t, keep+`true}]`))
	assert.ElementsMatch(t, []string{ipv4, automatic}, update(t, `[{"subnet_id":"`+ipv4+`"}]`))

	status, body := networkPolicySend(t, instance, http.MethodPut, port,
		`{"port":{"fixed_ips":[{"ip_address":"192.0.2.9","delete_subnet":true}]}}`, owner)
	assert.Equal(t, http.StatusInternalServerError, status, "%s", body)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/utils.py#L20-L35
func TestIPv6NetworkAddressBelongsToRouterPorts(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	root := networkPath + "/v2.0/"

	for _, test := range []struct {
		owner  string
		status int
	}{
		{"", http.StatusCreated},
		{"network:router_gateway", http.StatusCreated},
		{"network:router_interface", http.StatusCreated},
		{"network:ha_router_replicated_interface", http.StatusCreated},
		{"network:router_centralized_snat", http.StatusCreated},
		{"network:dhcp", http.StatusBadRequest},
		{"compute:nova", http.StatusBadRequest},
	} {
		t.Run("owner "+test.owner, func(t *testing.T) {
			network := createPolicyNetworkResource(t, instance, root+"networks", `{"network":{}}`, admin)
			subnet := createPolicyNetworkResource(t, instance, root+"subnets",
				`{"subnet":{"network_id":"`+network+`","cidr":"2001:db8::/64","ip_version":6}}`, admin)

			status, body := networkPolicySend(t, instance, http.MethodPost, root+"ports",
				`{"port":{"network_id":"`+network+`","device_owner":"`+test.owner+
					`","fixed_ips":[{"subnet_id":"`+subnet+`","ip_address":"2001:db8::"}]}}`, admin)

			assert.Equal(t, test.status, status, "%s", body)
			if test.status == http.StatusBadRequest {
				assert.Contains(t, string(body), `"InvalidIpForSubnet"`)
			}
		})
	}
}
