package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Neutron returns a member action's result without hiding the attributes that
// its other responses drop.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L224-L269
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/address_group_db.py#L35-L41
func TestAddressGroupActionsReportHiddenAttributesWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	group := createPolicyNetworkResource(t, instance, addressGroupsPath, `{"address_group":{}}`, token)
	path := addressGroupsPath + "/" + group
	send := func(method, path, body string) map[string]any {
		status, data := networkPolicySend(t, instance, method, path, body, token)
		require.Equal(t, http.StatusOK, status, "%s", data)
		var response struct {
			Group map[string]any `json:"address_group"`
		}
		require.NoError(t, json.Unmarshal(data, &response), "%s", data)
		return response.Group
	}

	added := send(http.MethodPut, path+"/add_addresses", `{"addresses":["10.0.0.0/24"]}`)
	createPolicyNetworkResource(t, instance, rbacPoliciesPath, `{"rbac_policy":{"object_type":"address_group",`+
		`"object_id":"`+group+`","action":"access_as_shared","target_tenant":"*"}}`, admin)
	removed := send(http.MethodPut, path+"/remove_addresses", `{"addresses":["10.0.0.0/24"]}`)
	shown := send(http.MethodGet, path, "")

	assert.Equal(t, false, added["shared"])
	assert.Equal(t, true, removed["shared"])
	assert.IsType(t, float64(0), added["standard_attr_id"])
	assert.NotZero(t, added["standard_attr_id"])
	assert.Equal(t, added["standard_attr_id"], removed["standard_attr_id"])
	assert.NotContains(t, shown, "shared")
	assert.NotContains(t, shown, "standard_attr_id")
}
