package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L953-L1010
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1361-L1375
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py#L244-L268
func TestNetworkAdminRefersToAnotherProjectWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member := owner.Token()
	ownerProject := tokenProjectID(t, owner)
	adminToken := issueAdminToken(t, instance, "")
	admin := adminToken.ID
	rulesPath := networkPath + "/v2.0/security-group-rules"
	create := func(path, body, token string) string {
		return createPolicyNetworkResource(t, instance, path, body, token)
	}
	send := func(method, path, body, token string) (int, map[string]map[string]any) {
		status, data := networkPolicySend(t, instance, method, path, body, token)
		var decoded map[string]map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded), "%s", data)
		return status, decoded
	}
	network := create(networksPath, `{"network":{"name":"member"}}`, member)
	adminNetwork := create(networksPath, `{"network":{"name":"admin"}}`, admin)
	ownerSubnet := create(networkPolicySubnetsPath,
		fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":"10.1.0.0/24","ip_version":4}}`, network), member)
	create(networkPolicySubnetsPath,
		fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":"10.2.0.0/24","ip_version":4}}`, adminNetwork), admin)
	group := create(securityGroupsPath, `{"security_group":{"name":"member"}}`, member)
	adminGroup := create(securityGroupsPath, `{"security_group":{"name":"admin"}}`, admin)
	router := create(routersPath,
		fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, externalNetworkID), member)
	status, _ := networkPolicySend(t, instance, http.MethodPut, routersPath+"/"+router+"/add_router_interface",
		fmt.Sprintf(`{"subnet_id":%q}`, ownerSubnet), member)
	require.Equal(t, http.StatusOK, status)
	port := create(portsPath, fmt.Sprintf(`{"port":{"network_id":%q}}`, network), member)

	subnetStatus, subnet := send(http.MethodPost, networkPolicySubnetsPath,
		fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":"10.3.0.0/24","ip_version":4}}`, network), admin)
	portStatus, adminPort := send(http.MethodPost, portsPath, fmt.Sprintf(
		`{"port":{"network_id":%q,"mac_address":"fa:16:3e:00:00:01","security_groups":[%q],`+
			`"fixed_ips":[{"subnet_id":%q}]}}`, network, group, ownerSubnet), admin)
	foreignGroupStatus, foreignGroup := send(http.MethodPost, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q,"security_groups":[%q]}}`, adminNetwork, group), admin)
	updateStatus, updated := send(http.MethodPut, portsPath+"/"+port,
		fmt.Sprintf(`{"port":{"security_groups":[%q]}}`, adminGroup), admin)
	usedRules := func() float64 {
		_, usage := send(http.MethodGet, quotasPath+"/"+adminToken.Project.ID+"/details.json", "", admin)
		require.Contains(t, usage["quota"], "security_group_rule")
		return usage["quota"]["security_group_rule"].(map[string]any)["used"].(float64)
	}
	before := usedRules()
	ruleStatus, rule := send(http.MethodPost, rulesPath, fmt.Sprintf(
		`{"security_group_rule":{"security_group_id":%q,"direction":"ingress","remote_group_id":%q}}`,
		group, adminGroup), admin)
	require.Equal(t, http.StatusCreated, ruleStatus, "%v", rule)
	ruleURL := rulesPath + "/" + rule["security_group_rule"]["id"].(string)
	shownStatus, shown := send(http.MethodGet, ruleURL, "", member)
	added := usedRules() - before
	deleteStatus, _ := networkPolicySend(t, instance, http.MethodDelete, ruleURL, "", member)
	floatingStatus, floating := send(http.MethodPost, floatingIPsPath, fmt.Sprintf(
		`{"floatingip":{"floating_network_id":%q,"port_id":%q,"router_id":%q}}`,
		externalNetworkID, port, router), admin)

	assert.Equal(t, http.StatusCreated, subnetStatus, "%v", subnet)
	assert.Equal(t, adminToken.Project.ID, subnet["subnet"]["project_id"])
	assert.Equal(t, http.StatusCreated, portStatus, "%v", adminPort)
	assert.Equal(t, adminToken.Project.ID, adminPort["port"]["project_id"])
	assert.Equal(t, []any{group}, adminPort["port"]["security_groups"])
	assert.Equal(t, http.StatusCreated, foreignGroupStatus, "%v", foreignGroup)
	assert.Equal(t, http.StatusOK, updateStatus, "%v", updated)
	assert.Equal(t, ownerProject, updated["port"]["project_id"])
	assert.Equal(t, []any{adminGroup}, updated["port"]["security_groups"])
	assert.Equal(t, adminToken.Project.ID, rule["security_group_rule"]["project_id"])
	assert.Equal(t, http.StatusOK, shownStatus, "%v", shown)
	assert.EqualValues(t, 1, added)
	assert.Equal(t, http.StatusNoContent, deleteStatus)
	assert.Equal(t, http.StatusCreated, floatingStatus, "%v", floating)
	assert.Equal(t, adminToken.Project.ID, floating["floatingip"]["project_id"])
}

func TestGophercloudAdminCreatesPortOnAnotherProjectNetwork(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	adminToken := issueAdminToken(t, instance, "")
	admin := adminNetworkClient(t, instance.URL, adminToken.ID)

	port, err := ports.Create(t.Context(), admin, ports.CreateOpts{NetworkID: network}).Extract()

	require.NoError(t, err)
	assert.Equal(t, adminToken.Project.ID, port.ProjectID)
}
