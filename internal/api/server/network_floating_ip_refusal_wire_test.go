package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1357-L1545
func TestNeutronFloatingIPRefusalMessagesWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token := provider.Token()
	admin := issueAdminToken(t, instance, "").ID
	externalID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	status, body := networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+externalID,
		`{"network":{"router:external":true}}`, admin)
	require.Equal(t, http.StatusOK, status, "%s", body)
	createPolicyNetworkResource(t, instance, subnetsPath,
		`{"subnet":{"network_id":"`+externalID+`","ip_version":4,"cidr":"192.0.2.0/24"}}`, token)
	internalID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	subnetID := createPolicyNetworkResource(t, instance, subnetsPath,
		`{"subnet":{"network_id":"`+internalID+`","ip_version":4,"cidr":"10.0.0.0/24"}}`, token)
	portID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/ports",
		`{"port":{"network_id":"`+internalID+`"}}`, token)
	floatingIPs := networkPath + "/v2.0/floatingips"
	floatingID := createPolicyNetworkResource(t, instance, floatingIPs,
		`{"floatingip":{"floating_network_id":"`+externalID+`"}}`, token)
	item := floatingIPs + "/" + floatingID

	for _, test := range []struct {
		method, path, attributes, kind, message string
		status                                  int
	}{
		{
			http.MethodPost, floatingIPs, `"floating_network_id":"` + internalID + `"`, "BadRequest",
			"Bad floatingip request: Network " + internalID + " is not a valid external network.",
			http.StatusBadRequest,
		},
		{
			http.MethodPut, item, `"fixed_ip_address":"10.0.0.9"`, "BadRequest",
			"Bad floatingip request: fixed_ip_address cannot be specified without a port_id.",
			http.StatusBadRequest,
		},
		{
			http.MethodPut, item, `"port_id":"` + portID + `","fixed_ip_address":"10.0.0.99"`, "BadRequest",
			"Bad floatingip request: Port " + portID + " does not have fixed ip 10.0.0.99.",
			http.StatusBadRequest,
		},
		{
			http.MethodPut, item, `"port_id":"` + portID + `"`, "ExternalGatewayForFloatingIPNotFound",
			"External network " + externalID + " is not reachable from subnet " + subnetID +
				".  Therefore, cannot associate Port " + portID + " with a Floating IP.",
			http.StatusNotFound,
		},
	} {
		status, body := networkPolicySend(t, instance, test.method, test.path,
			`{"floatingip":{`+test.attributes+`}}`, token)

		assert.Equal(t, test.status, status, test.attributes)
		assert.JSONEq(t, neutronError(test.kind, test.message), string(body), test.attributes)
	}

	service, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	_, err = floatingips.Update(t.Context(), service, floatingID, floatingips.UpdateOpts{PortID: &portID}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
