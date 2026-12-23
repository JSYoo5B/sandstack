package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py
func TestNeutronAdministratorWritesForeignTagsWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	groupID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/security-groups",
		`{"security_group":{"name":"tagged"}}`, owner.Token())

	for collection, id := range map[string]string{"networks": networkID, "security-groups": groupID} {
		path := networkPath + "/v2.0/" + collection + "/" + id + "/tags"
		status, body := networkPolicySend(t, instance, http.MethodPut, path, `{"tags":["a"]}`, admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		status, body = networkPolicySend(t, instance, http.MethodPut, path+"/b", "", admin)
		require.Equal(t, http.StatusCreated, status, "%s", body)
		status, body = networkPolicySend(t, instance, http.MethodGet, path, "", admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, `{"tags":["a","b"]}`, string(body))
		status, body = networkPolicySend(t, instance, http.MethodDelete, path, "", admin)
		assert.Equal(t, http.StatusNoContent, status, "%s", body)
	}

	provider := owner
	provider.SetToken(admin)
	service, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	require.NoError(t, attributestags.Add(t.Context(), service, "networks", networkID, "sdk").ExtractErr())
}
