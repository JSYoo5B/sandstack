package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/external_net_db.py#L156-L159
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/external_net_db.py#L258-L261
func TestDeletingANetworkDeletesItsIdleFloatingIPs(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	stranger := imagePolicyToken(t, instance, createPolicyProject(t, instance, admin, "other"), "member")
	root := networkPath + "/v2.0/"
	external := func(t *testing.T) string {
		t.Helper()
		network := createPolicyNetworkResource(t, instance, root+"networks", `{"network":{}}`, owner)
		createPolicyNetworkResource(t, instance, root+"subnets",
			`{"subnet":{"network_id":"`+network+`","cidr":"198.51.100.0/24","ip_version":4}}`, owner)
		status, body := networkPolicySend(t, instance, http.MethodPut, root+"networks/"+network,
			`{"network":{"router:external":true}}`, admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		return network
	}
	allocate := func(t *testing.T, network, token string) string {
		t.Helper()
		return root + "floatingips/" + createPolicyNetworkResource(t, instance, root+"floatingips",
			`{"floatingip":{"floating_network_id":"`+network+`"}}`, token)
	}

	t.Run("deleted with the network", func(t *testing.T) {
		network := external(t)
		address := allocate(t, network, owner)

		status, body := networkPolicySend(t, instance, http.MethodDelete, root+"networks/"+network, "", owner)

		assert.Equal(t, http.StatusNoContent, status, "%s", body)
		status, body = networkPolicySend(t, instance, http.MethodGet, address, "", owner)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	})

	t.Run("deleted before the network is found in use", func(t *testing.T) {
		network := external(t)
		address := allocate(t, network, owner)
		port := createPolicyNetworkResource(t, instance, root+"ports", `{"port":{"network_id":"`+network+`"}}`, owner)

		status, body := networkPolicySend(t, instance, http.MethodDelete, root+"networks/"+network, "", owner)

		assert.Equal(t, http.StatusConflict, status, "%s", body)
		assert.Contains(t, string(body), "id for these ports is: "+port+".")
		status, body = networkPolicySend(t, instance, http.MethodGet, address, "", owner)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	})

	t.Run("another project's stops the owner", func(t *testing.T) {
		network := external(t)
		address := allocate(t, network, stranger)

		status, body := networkPolicySend(t, instance, http.MethodDelete, root+"networks/"+network, "", owner)

		assert.Equal(t, http.StatusNotFound, status, "%s", body)
		assert.Contains(t, string(body), `"FloatingIPNotFound"`)
		status, body = networkPolicySend(t, instance, http.MethodGet, address, "", stranger)
		assert.Equal(t, http.StatusOK, status, "%s", body)
		status, body = networkPolicySend(t, instance, http.MethodDelete, root+"networks/"+network, "", admin)
		assert.Equal(t, http.StatusNoContent, status, "%s", body)
		status, body = networkPolicySend(t, instance, http.MethodGet, address, "", stranger)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	})
}
