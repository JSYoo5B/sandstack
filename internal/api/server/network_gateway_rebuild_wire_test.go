package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type gatewayRebuildFixture struct {
	l3SchedulerFixture
	network string
	router  string
}

func newGatewayRebuildFixture(t *testing.T, subnet string) gatewayRebuildFixture {
	t.Helper()
	f := gatewayRebuildFixture{l3SchedulerFixture: newL3SchedulerFixture(t)}
	f.network = createPolicyNetworkResource(t, f.instance, networksPath,
		`{"network":{"router:external":true}}`, f.admin)
	createPolicyNetworkResource(t, f.instance, subnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"cidr":"198.51.100.0/24","ip_version":4%s}}`, f.network, subnet), f.admin)
	f.router = createPolicyNetworkResource(t, f.instance, schedulerRoutersPath,
		fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, f.network), f.admin)
	return f
}

// hostsAfter removes the router from its host before a PUT and returns the
// hosts that it has afterwards.
func (f gatewayRebuildFixture) hostsAfter(t *testing.T, path, body string) map[string]any {
	t.Helper()
	if len(f.priorities(t, f.router)) > 0 {
		f.change(t, http.MethodDelete, f.binding(f.gateway, f.router), "", http.StatusNoContent)
	}
	status, data := f.send(t, http.MethodPut, schedulerRoutersPath+"/"+f.router+path, body, f.admin)
	require.Equal(t, http.StatusOK, status, data)
	return f.priorities(t, f.router)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1525-L1577
func TestGatewayAddressChangeHostsRouterAgainOnlyWithSNATWire(t *testing.T) {
	f := newGatewayRebuildFixture(t, "")
	address := func(ip string) string {
		return fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q,`+
			`"external_fixed_ips":[{"ip_address":%q}]}}}`, f.network, ip)
	}

	assert.Empty(t, f.hostsAfter(t, "", address("198.51.100.50")), "no SNAT rule")

	internal := createPolicyNetworkResource(t, f.instance, networksPath, `{"network":{}}`, f.admin)
	subnet := createPolicyNetworkResource(t, f.instance, subnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"cidr":"10.30.0.0/24","ip_version":4}}`, internal), f.admin)
	assert.Empty(t, f.hostsAfter(t, "/add_router_interface", fmt.Sprintf(`{"subnet_id":%q}`, subnet)))
	assert.Empty(t, f.hostsAfter(t, "", address("198.51.100.50")), "unchanged address")
	assert.Equal(t, map[string]any{f.gateway: float64(32767)},
		f.hostsAfter(t, "", address("198.51.100.51")), "SNAT rule")
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1497-L1558
func TestSubnetWithoutDefaultRouteHostsRouterAgainOnEveryUpdateWire(t *testing.T) {
	f := newGatewayRebuildFixture(t, `,"gateway_ip":null`)
	highest := map[string]any{f.gateway: float64(32767)}

	assert.Equal(t, highest, f.hostsAfter(t, "", `{"router":{"name":"renamed"}}`))
	assert.Equal(t, highest, f.hostsAfter(t, "/add_extraroutes",
		`{"router":{"routes":[{"destination":"10.90.0.0/16","nexthop":"198.51.100.200"}]}}`))
}
