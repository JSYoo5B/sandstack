package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The get_*:tags rules of networks, subnets, and ports leave out the service
// role, which their get_* rules admit.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/port.py#L472-L481
func TestServiceRoleResponsesLeaveOutTags(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member, projectID := owner.Token(), tokenProjectID(t, owner)
	service := imagePolicyToken(t, instance, projectID, "service")
	admin := issueAdminToken(t, instance, "").ID
	path := networkPath + "/v2.0"
	list := func(t *testing.T, collection, query, token string) []map[string]json.RawMessage {
		t.Helper()
		status, data := networkPolicySend(t, instance, http.MethodGet, path+"/"+collection+query, "", token)
		require.Equal(t, http.StatusOK, status, "%s", data)
		return decodeComputeList(t, data, collection)
	}

	networkID := createPolicyNetworkResource(t, instance, path+"/networks",
		`{"network":{"name":"b-private"}}`, member)
	subnetID := createPolicyNetworkResource(t, instance, path+"/subnets",
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"10.60.0.0/24"}}`, member)
	portID := createPolicyNetworkResource(t, instance, path+"/ports",
		`{"port":{"network_id":"`+networkID+`","tags":["blue"]}}`, member)

	for collection, resource := range map[string]struct{ name, id string }{
		"networks": {"network", networkID},
		"subnets":  {"subnet", subnetID},
		"ports":    {"port", portID},
	} {
		t.Run(collection, func(t *testing.T) {
			url := path + "/" + collection + "/" + resource.id

			var shown map[string]map[string]json.RawMessage
			status, data := networkPolicySend(t, instance, http.MethodGet, url, "", service)
			require.Equal(t, http.StatusOK, status, "%s", data)
			require.NoError(t, json.Unmarshal(data, &shown))
			assert.Contains(t, shown[resource.name], "id")
			assert.NotContains(t, shown[resource.name], "tags")

			listed := list(t, collection, "?id="+resource.id, service)
			require.Len(t, listed, 1)
			assert.NotContains(t, listed[0], "tags")

			listed = list(t, collection, "?id="+resource.id, member)
			require.Len(t, listed, 1)
			assert.Contains(t, listed[0], "tags")
		})
	}

	status, data := networkPolicySend(t, instance, http.MethodPost, path+"/ports",
		`{"port":{"network_id":"`+networkID+`"}}`, service)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	assert.NotContains(t, string(data), `"tags"`)

	sharedID := createPolicyNetworkResource(t, instance, path+"/networks",
		`{"network":{"name":"a-shared","shared":true}}`, admin)
	for direction, tagged := range map[string]bool{"asc": true, "desc": false} {
		t.Run("first network decides "+direction, func(t *testing.T) {
			listed := list(t, "networks",
				"?id="+networkID+"&id="+sharedID+"&sort_key=name&sort_dir="+direction, service)

			require.Len(t, listed, 2)
			for _, network := range listed {
				_, found := network["tags"]
				assert.Equal(t, tagged, found)
			}
		})
	}
}
