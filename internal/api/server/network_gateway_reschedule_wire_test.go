package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1525-L1577
func TestDefaultRouteBFDChangeHostsRouterAgainWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	router := f.router(t, true)
	path := schedulerRoutersPath + "/" + router
	highest := map[string]any{f.gateway: float64(32767)}

	for _, step := range []struct {
		enabled bool
		hosts   map[string]any
	}{
		{false, map[string]any{}},
		{true, highest},
		{true, map[string]any{}},
		{false, highest},
	} {
		f.change(t, http.MethodDelete, f.binding(f.gateway, router), "", http.StatusNoContent)
		require.Empty(t, f.priorities(t, router))

		status, data := f.send(t, http.MethodPut, path,
			fmt.Sprintf(`{"router":{"enable_default_route_bfd":%t}}`, step.enabled), f.admin)

		require.Equal(t, http.StatusOK, status, data)
		assert.Equal(t, step.hosts, f.priorities(t, router), "BFD %t", step.enabled)
		if len(step.hosts) == 0 {
			f.change(t, http.MethodPost, agentsPath+"/"+f.gateway+"/l3-routers",
				fmt.Sprintf(`{"router_id":%q}`, router), http.StatusCreated)
		}
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L2196-L2228
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1553-L1555
func TestNewExternalSubnetHostsRouterAgainWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	external := createPolicyNetworkResource(t, f.instance, networksPath,
		`{"network":{"router:external":true}}`, f.admin)
	addSubnet := func(attributes string) {
		t.Helper()
		createPolicyNetworkResource(t, f.instance, subnetsPath,
			fmt.Sprintf(`{"subnet":{"network_id":%q,%s}}`, external, attributes), f.admin)
	}
	addSubnet(`"cidr":"198.51.100.0/24","ip_version":4`)
	router := createPolicyNetworkResource(t, f.instance, schedulerRoutersPath,
		fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, external), f.admin)
	f.change(t, http.MethodDelete, f.binding(f.gateway, router), "", http.StatusNoContent)

	addSubnet(`"cidr":"192.0.2.0/24","ip_version":4`)
	assert.Empty(t, f.priorities(t, router))
	addSubnet(`"cidr":"2001:db8:1::/64","ip_version":6`)
	assert.Equal(t, map[string]any{f.gateway: float64(32767)}, f.priorities(t, router))
}
