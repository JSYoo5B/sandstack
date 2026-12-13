package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const networkPolicySubnetsPath = networkPath + "/v2.0/subnets"

func networkPolicySend(t *testing.T, instance *httptest.Server, method, path, body, token string) (int, []byte) {
	t.Helper()
	status, _, data := request(t, instance, method, path, body, map[string]string{"X-Auth-Token": token})
	return status, data
}

func createPolicyNetworkResource(t *testing.T, instance *httptest.Server, path, body, token string) string {
	t.Helper()
	status, data := networkPolicySend(t, instance, http.MethodPost, path, body, token)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created map[string]struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	for _, resource := range created {
		return resource.ID
	}
	require.FailNow(t, "the response contains no resource")
	return ""
}

func neutronPolicyRefusal(rule string) string {
	return `{"NeutronError":{"type":"PolicyNotAuthorized","message":"` + rule +
		` is disallowed by policy","detail":""}}`
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/router.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/policy_enforcement.py#L71-L146
func TestNetworkReaderWritesRefusedWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	reader := imagePolicyToken(t, instance, tokenProjectID(t, owner), "reader")
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"owned"}}`, owner.Token())
	routerID := createPolicyNetworkResource(t, instance, routersPath, `{"router":{"name":"owned"}}`, owner.Token())
	networkURL := networksPath + "/" + networkID
	routerURL := routersPath + "/" + routerID
	_, baseline := networkPolicySend(t, instance, http.MethodGet, networkURL, "", owner.Token())

	for _, test := range []struct {
		name, method, path, body, rule string
	}{
		{"create network", http.MethodPost, networksPath, `{"network":{"name":"reader"}}`, "rule:create_network"},
		{"create shared network", http.MethodPost, networksPath, `{"network":{"shared":true}}`,
			"(rule:create_network and rule:create_network:shared)"},
		{"update network", http.MethodPut, networkURL, `{"network":{"name":"x"}}`, "rule:update_network"},
		{"update port security", http.MethodPut, networkURL, `{"network":{"port_security_enabled":false}}`,
			"(rule:update_network and rule:update_network:port_security_enabled)"},
		{"delete network", http.MethodDelete, networkURL, "", "rule:delete_network"},
		{"create subnet", http.MethodPost, networkPolicySubnetsPath,
			`{"subnet":{"network_id":"` + networkID + `","cidr":"10.9.0.0/24","ip_version":4}}`, "rule:create_subnet"},
		{"create port", http.MethodPost, portsPath, `{"port":{"network_id":"` + networkID + `"}}`, "rule:create_port"},
		{"create router", http.MethodPost, routersPath, `{"router":{"name":"reader"}}`, "rule:create_router"},
		{"update router", http.MethodPut, routerURL, `{"router":{"name":"x"}}`, "rule:update_router"},
		{"add extra routes", http.MethodPut, routerURL + "/add_extraroutes", `{"router":{"routes":[]}}`,
			"rule:add_extraroutes"},
		{"create security group", http.MethodPost, securityGroupsPath, `{"security_group":{"name":"reader"}}`,
			"rule:create_security_group"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, reader)

			assert.Equal(t, http.StatusForbidden, status)
			assert.JSONEq(t, neutronPolicyRefusal(test.rule), string(body))
		})
	}

	status, shown := networkPolicySend(t, instance, http.MethodGet, networkURL, "", reader)
	listStatus, listed := networkPolicySend(t, instance, http.MethodGet, networksPath, "", reader)
	_, current := networkPolicySend(t, instance, http.MethodGet, networkURL, "", owner.Token())
	assert.Equal(t, http.StatusOK, status, "%s", shown)
	assert.Equal(t, http.StatusOK, listStatus, "%s", listed)
	assert.Contains(t, string(listed), networkID)
	assert.JSONEq(t, string(baseline), string(current))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L377-L399
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/policy_enforcement.py#L71-L146
func TestNetworkRoleWithoutReaderHidesProjectResourceWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/roles", `{"role":{"name":"observer"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	observer := imagePolicyToken(t, instance, tokenProjectID(t, owner), "observer")
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"owned"}}`, owner.Token())
	networkURL := networksPath + "/" + networkID
	notFound := `{"NeutronError":{"type":"HTTPNotFound","message":"The resource could not be found.","detail":""}}`

	showStatus, shown := networkPolicySend(t, instance, http.MethodGet, networkURL, "", observer)
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, networkURL,
		`{"network":{"name":"observer"}}`, observer)
	listStatus, listed := networkPolicySend(t, instance, http.MethodGet, networksPath, "", observer)

	assert.Equal(t, http.StatusNotFound, showStatus)
	assert.JSONEq(t, notFound, string(shown))
	assert.Equal(t, http.StatusNotFound, updateStatus)
	assert.JSONEq(t, notFound, string(updated))
	assert.Equal(t, http.StatusOK, listStatus, "%s", listed)
	assert.NotContains(t, string(listed), networkID)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191
func TestNetworkAdminReachesAnotherProjectWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"owned"}}`, owner.Token())
	routerID := createPolicyNetworkResource(t, instance, routersPath, `{"router":{"name":"owned"}}`, owner.Token())
	adminNetworkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"admin"}}`, admin)

	shownStatus, shown := networkPolicySend(t, instance, http.MethodGet, networksPath+"/"+networkID, "", admin)
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+networkID,
		`{"network":{"name":"renamed"}}`, admin)
	routerStatus, router := networkPolicySend(t, instance, http.MethodGet, routersPath+"/"+routerID, "", admin)
	hiddenStatus, hidden := networkPolicySend(t, instance, http.MethodGet,
		networksPath+"/"+adminNetworkID, "", owner.Token())
	deleteStatus, deleted := networkPolicySend(t, instance, http.MethodDelete, networksPath+"/"+networkID, "", admin)
	_, gone := networkPolicySend(t, instance, http.MethodGet, networksPath+"/"+networkID, "", owner.Token())

	assert.Equal(t, http.StatusOK, shownStatus, "%s", shown)
	assert.Contains(t, string(shown), `"project_id":"`+tokenProjectID(t, owner)+`"`)
	assert.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	assert.Contains(t, string(updated), `"name":"renamed"`)
	assert.Equal(t, http.StatusOK, routerStatus, "%s", router)
	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.Contains(t, string(hidden), `"type":"NetworkNotFound"`)
	assert.Equal(t, http.StatusNoContent, deleteStatus, "%s", deleted)
	assert.Contains(t, string(gone), `"type":"NetworkNotFound"`)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py
func TestNetworkAdminCreatesSharedNetworkWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID

	networkID := createPolicyNetworkResource(t, instance, networksPath,
		`{"network":{"name":"shared","shared":true}}`, admin)
	status, body := networkPolicySend(t, instance, http.MethodGet, networksPath+"/"+networkID, "", owner.Token())

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"shared":true`)
}
