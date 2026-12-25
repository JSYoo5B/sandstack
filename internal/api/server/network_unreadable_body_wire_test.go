package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/extraroute_db.py#L220-L253
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/body_validation.py#L35-L80
func TestNetworkExtraRouteActionWithoutRoutesWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	router := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, owner.Token())
	failed := neutronErrorBody("HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")

	for _, action := range []string{"add_extraroutes", "remove_extraroutes"} {
		for _, body := range []string{``, `{}`, `{"router":{}}`} {
			t.Run(action+" "+body, func(t *testing.T) {
				status, response := networkPolicySend(t, instance, http.MethodPut,
					routersPath+"/"+router+"/"+action, body, owner.Token())

				assert.Equal(t, http.StatusInternalServerError, status)
				assert.JSONEq(t, failed, string(response))
			})
		}
	}
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L229-L244
func TestGophercloudSubnetCIDRWithoutPrefixLengthIsOneHost(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	for _, test := range []struct {
		version         gophercloud.IPVersion
		address, stored string
	}{
		{gophercloud.IPv4, "10.3.0.5", "10.3.0.5/32"},
		{gophercloud.IPv6, "fd00::1", "fd00::1/128"},
	} {
		t.Run(test.address, func(t *testing.T) {
			network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
			disabled := false

			subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
				NetworkID: network, CIDR: test.address, IPVersion: test.version, EnableDHCP: &disabled,
			}).Extract()

			require.NoError(t, err)
			assert.Equal(t, test.stored, subnet.CIDR)
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/floatingip.py
//
// The definition of router_id does not enforce its policy.
//
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/floatingip_router_writable.py
func TestNetworkReaderFloatingIPRouterRefusalWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	reader := imagePolicyToken(t, instance, tokenProjectID(t, owner), "reader")
	router := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, owner.Token())

	status, body := networkPolicySend(t, instance, http.MethodPost, floatingIPsPath, fmt.Sprintf(
		`{"floatingip":{"floating_network_id":%q,"router_id":%q}}`, externalNetworkID, router), reader)

	assert.Equal(t, http.StatusForbidden, status)
	assert.JSONEq(t, neutronPolicyRefusal("rule:create_floatingip"), string(body))
}
