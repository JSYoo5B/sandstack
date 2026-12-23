package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/constants.py#L80-L86
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L295-L350
func TestRouterOwnedPortsTakeNoAutomaticAddressWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	create := func(path, body string) string {
		return createPolicyNetworkResource(t, instance, path, body, admin)
	}
	network := create(networksPath, `{"network":{"name":"v6"}}`)
	port := func(owner, fields string) string {
		return create(networkPath+"/v2.0/ports",
			fmt.Sprintf(`{"port":{"network_id":%q,"device_owner":%q%s}}`, network, owner, fields))
	}
	owners := []string{
		"network:router_interface_distributed", "network:ha_router_replicated_interface",
		"network:router_centralized_snat",
	}
	var existing []string
	for _, owner := range owners {
		existing = append(existing, port(owner, ""))
	}
	subnet := create(networkPath+"/v2.0/subnets", fmt.Sprintf(`{"subnet":{"network_id":%q,"ip_version":6,`+
		`"cidr":"2001:db8::/64","ipv6_address_mode":"slaac","ipv6_ra_mode":"slaac"}}`, network))

	for i, owner := range owners {
		_, unchanged := networkPolicySend(t, instance, http.MethodGet,
			networkPath+"/v2.0/ports/"+existing[i], "", admin)
		chosen := port(owner, fmt.Sprintf(`,"fixed_ips":[{"subnet_id":%q}]`, subnet))
		_, allocated := networkPolicySend(t, instance, http.MethodGet, networkPath+"/v2.0/ports/"+chosen, "", admin)

		assert.Contains(t, string(unchanged), `"fixed_ips":[]`, owner)
		assert.Contains(t, string(allocated), `"ip_address":"2001:db8::1"`, owner)
		networkPolicySend(t, instance, http.MethodDelete, networkPath+"/v2.0/ports/"+chosen, "", admin)
	}
}
