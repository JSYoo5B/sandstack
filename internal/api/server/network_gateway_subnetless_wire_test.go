package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A gateway on another network gets a new port, which ML2/OVN does not find
// among the router's ports when it has no address to compare.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L571-L586
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1536-L1550
func TestGatewayMoveToNetworkWithoutSubnetsKeepsHostsWire(t *testing.T) {
	f := newGatewayRebuildFixture(t, "")
	highest := map[string]any{f.gateway: float64(32767)}
	external := func() string {
		return createPolicyNetworkResource(t, f.instance, networksPath, `{"network":{"router:external":true}}`, f.admin)
	}
	addSubnet := func(network, cidr string) {
		createPolicyNetworkResource(t, f.instance, subnetsPath, fmt.Sprintf(
			`{"subnet":{"network_id":%q,"cidr":%q,"ip_version":4}}`, network, cidr), f.admin)
	}
	moveTo := func(network string) string {
		return fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, network)
	}
	bare, addressed := external(), external()
	addSubnet(addressed, "203.0.113.0/24")

	assert.Equal(t, highest, f.hostsAfter(t, "", moveTo(addressed)), "another subnet")
	f.change(t, http.MethodPut, f.binding(f.gateway, f.router), `{"ha_chassis_priority":5}`, http.StatusOK)
	status, data := f.send(t, http.MethodPut, schedulerRoutersPath+"/"+f.router, moveTo(bare), f.admin)
	require.Equal(t, http.StatusOK, status, data)
	require.Contains(t, data, bare)
	assert.Equal(t, map[string]any{f.gateway: float64(5)}, f.priorities(t, f.router), "no subnet")
	assert.Empty(t, f.hostsAfter(t, "", `{"router":{"name":"renamed"}}`), "later update")

	addSubnet(bare, "192.0.2.0/24")
	assert.Equal(t, highest, f.priorities(t, f.router), "first subnet")
}
