package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L709-L743
func TestRouterGatewayNetworkSubnetOverlapsItself(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	client := adminNetworkClient(t, instance.URL, token)
	externalID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks",
		`{"network":{"router:external":true}}`, token)
	createPolicyNetworkResource(t, instance, "/network/v2.0/subnets",
		`{"subnet":{"network_id":"`+externalID+`","ip_version":4,"cidr":"192.0.2.0/24"}}`, token)
	routerID := createPolicyNetworkResource(t, instance, "/network/v2.0/routers",
		`{"router":{"external_gateway_info":{"network_id":"`+externalID+`"}}}`, token)
	laterID := createPolicyNetworkResource(t, instance, "/network/v2.0/subnets",
		`{"subnet":{"network_id":"`+externalID+`","ip_version":4,"cidr":"198.51.100.0/24"}}`, token)

	_, err := routers.AddInterface(t.Context(), client, routerID,
		routers.AddInterfaceOpts{SubnetID: laterID}).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.Contains(t, err.Error(), "Cidr 198.51.100.0/24 of subnet "+laterID+
		" overlaps with cidr 198.51.100.0/24 of subnet "+laterID+".")
}
