package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func neutronErrorBody(kind, message string) string {
	encoded, _ := json.Marshal(message)
	return `{"NeutronError":{"type":"` + kind + `","message":` + string(encoded) + `,"detail":""}}`
}

func listedIDs(t *testing.T, body []byte, collection string) []string {
	t.Helper()
	var listed map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &listed))
	var items []struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(listed[collection], &items))
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	return ids
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/model_query.py#L134-L173
func TestNetworkAdminListsEveryProjectWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	ownerProject := tokenProjectID(t, owner)
	adminToken := issueAdminToken(t, instance, "")
	admin := adminToken.ID
	ownNetwork := createPolicyNetworkResource(t, instance, networksPath,
		`{"network":{"name":"member"}}`, owner.Token())
	adminNetwork := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"admin"}}`, admin)
	ownRouter := createPolicyNetworkResource(t, instance, routersPath, `{"router":{"name":"member"}}`, owner.Token())
	ownGroup := createPolicyNetworkResource(t, instance, securityGroupsPath,
		`{"security_group":{"name":"member"}}`, owner.Token())
	tagStatus, tagBody := networkPolicySend(t, instance, http.MethodPut,
		networksPath+"/"+ownNetwork+"/tags/blue", "", owner.Token())
	require.Equal(t, http.StatusCreated, tagStatus, "%s", tagBody)

	_, memberListed := networkPolicySend(t, instance, http.MethodGet, networksPath, "", owner.Token())
	_, adminListed := networkPolicySend(t, instance, http.MethodGet, networksPath, "", admin)
	_, byProject := networkPolicySend(t, instance, http.MethodGet,
		networksPath+"?project_id="+ownerProject, "", admin)
	_, byTenant := networkPolicySend(t, instance, http.MethodGet,
		networksPath+"?tenant_id="+adminToken.Project.ID+"&sort_key=name&sort_dir=asc", "", admin)
	_, tagged := networkPolicySend(t, instance, http.MethodGet, networksPath+"?tags=blue", "", admin)
	pageStatus, page := networkPolicySend(t, instance, http.MethodGet,
		networksPath+"?limit=1&marker="+ownNetwork+"&project_id="+ownerProject, "", admin)
	_, routerList := networkPolicySend(t, instance, http.MethodGet, routersPath, "", admin)
	_, groupList := networkPolicySend(t, instance, http.MethodGet,
		securityGroupsPath+"?project_id="+ownerProject, "", admin)
	_, ruleList := networkPolicySend(t, instance, http.MethodGet,
		networkPath+"/v2.0/security-group-rules?security_group_id="+ownGroup, "", admin)

	assert.NotContains(t, listedIDs(t, memberListed, "networks"), adminNetwork)
	assert.Contains(t, listedIDs(t, adminListed, "networks"), ownNetwork)
	assert.Contains(t, listedIDs(t, adminListed, "networks"), adminNetwork)
	assert.Contains(t, listedIDs(t, adminListed, "networks"), externalNetworkID)
	assert.NotContains(t, listedIDs(t, byProject, "networks"), adminNetwork)
	assert.Contains(t, listedIDs(t, byProject, "networks"), ownNetwork)
	assert.Equal(t, []string{adminNetwork, externalNetworkID}, listedIDs(t, byTenant, "networks"))
	assert.Equal(t, []string{ownNetwork}, listedIDs(t, tagged, "networks"))
	assert.Equal(t, http.StatusOK, pageStatus, "%s", page)
	assert.NotContains(t, listedIDs(t, page, "networks"), ownNetwork)
	assert.Contains(t, listedIDs(t, routerList, "routers"), ownRouter)
	assert.Contains(t, listedIDs(t, groupList, "security_groups"), ownGroup)
	assert.Len(t, listedIDs(t, ruleList, "security_group_rules"), 2)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py#L96-L171
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/quotas.py#L27-L83
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L712-L775
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L61-L76
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L583-L618
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/exceptions/__init__.py#L782-L783
func TestNetworkQuotaAdministrationWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	project := tokenProjectID(t, owner)
	admin := issueAdminToken(t, instance, "").ID
	manager := imagePolicyToken(t, instance, project, "manager")
	path := quotasPath + "/" + project

	for _, test := range []struct {
		name, body, kind, message string
	}{
		{"bulk", `{"quota":{},"quotas":[]}`, "HTTPBadRequest", "Bulk operation not supported"},
		{"malformed", `{`, "MalformedRequestBody", "Malformed request body: Cannot understand JSON."},
		{"unknown", `{"quota":{"widget":1}}`, "HTTPBadRequest", "Unrecognized attribute(s) 'widget'"},
		{"text", `{"quota":{"network":"many"}}`, "InvalidInput",
			"Invalid input for operation: 'many' is not an integer."},
		{"null", `{"quota":{"network":null}}`, "InvalidInput",
			"Invalid input for operation: 'None' is not an integer."},
		{"too small", `{"quota":{"network":-2}}`, "HTTPBadRequest",
			"Invalid input for network. Reason: '-2' is too small - must be at least '-1'."},
		{"too large", `{"quota":{"port":2147483648}}`, "HTTPBadRequest",
			"Invalid input for port. Reason: '2147483648' is too large - must be no larger than '2147483647'."},
		{"below usage", `{"quota":{"network":0}}`, "HTTPBadRequest",
			"Quota limit 0 for network must be greater than or equal to already used 1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodPut, path, test.body, admin)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body))
		})
	}

	for _, body := range []string{"", `{}`, `[]`, `{"limits":{}}`, `{"quotas":[]}`, `{"quota":null}`, `{"quota":5}`} {
		status, response := networkPolicySend(t, instance, http.MethodPut, path, body, admin)

		assert.Equal(t, http.StatusInternalServerError, status, "%q", body)
		assert.JSONEq(t, neutronErrorBody("HTTPInternalServerError",
			"Request Failed: internal server error while processing your request."), string(response))
	}

	memberPut, memberPutBody := networkPolicySend(t, instance, http.MethodPut, path, `{"quota":{"network":5}}`,
		owner.Token())
	managerPut, managerPutBody := networkPolicySend(t, instance, http.MethodPut, path, `{"quota":{"network":5}}`,
		manager)
	memberList, memberListBody := networkPolicySend(t, instance, http.MethodGet, quotasPath, "", owner.Token())
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, path,
		`{"quota":{"network":"5","router":-1,"check_limit":true}}`, admin)
	forcedStatus, forced := networkPolicySend(t, instance, http.MethodPut, path,
		`{"quota":{"subnet":0,"force":true}}`, admin)
	adminList, adminListBody := networkPolicySend(t, instance, http.MethodGet, quotasPath, "", admin)
	managerList, managerListBody := networkPolicySend(t, instance, http.MethodGet, quotasPath, "", manager)
	memberDelete, memberDeleteBody := networkPolicySend(t, instance, http.MethodDelete, path, "", owner.Token())
	deleteStatus, deleted := networkPolicySend(t, instance, http.MethodDelete, path, "", admin)
	missingStatus, missing := networkPolicySend(t, instance, http.MethodDelete, path, "", admin)
	_, restored := networkPolicySend(t, instance, http.MethodGet, path, "", owner.Token())

	limits := func(network, subnet, router int) string {
		return fmt.Sprintf(`{"network":%d,"subnet":%d,"subnetpool":-1,"port":500,"router":%d,"router_route":30,"floatingip":50,`+
			`"security_group":10,"security_group_rule":100,"rbac_policy":10,"trunk":-1}`, network, subnet, router)
	}
	assert.Equal(t, http.StatusForbidden, memberPut)
	assert.JSONEq(t, neutronErrorBody("PolicyNotAuthorized", "rule:update_quota is disallowed by policy"), string(memberPutBody))
	assert.Equal(t, http.StatusForbidden, managerPut)
	assert.JSONEq(t, neutronErrorBody("PolicyNotAuthorized", "rule:update_quota is disallowed by policy"), string(managerPutBody))
	assert.Equal(t, http.StatusForbidden, memberList)
	assert.JSONEq(t, neutronErrorBody("PolicyNotAuthorized", "rule:get_quota is disallowed by policy"), string(memberListBody))
	assert.Equal(t, http.StatusOK, updateStatus)
	assert.JSONEq(t, `{"quota":`+limits(5, 100, -1)+`}`, string(updated))
	assert.Equal(t, http.StatusOK, forcedStatus)
	assert.JSONEq(t, `{"quota":`+limits(5, 0, -1)+`}`, string(forced))
	assert.Equal(t, http.StatusOK, adminList)
	entry := `{"quotas":[` + limits(5, 0, -1)[:len(limits(5, 0, -1))-1] +
		`,"project_id":"` + project + `","tenant_id":"` + project + `"}]}`
	assert.JSONEq(t, entry, string(adminListBody))
	assert.Equal(t, http.StatusOK, managerList)
	assert.JSONEq(t, entry, string(managerListBody))
	assert.Equal(t, http.StatusForbidden, memberDelete)
	assert.JSONEq(t, neutronErrorBody("PolicyNotAuthorized", "rule:delete_quota is disallowed by policy"),
		string(memberDeleteBody))
	assert.Equal(t, http.StatusNoContent, deleteStatus, "%s", deleted)
	assert.Empty(t, deleted)
	assert.Equal(t, http.StatusNotFound, missingStatus)
	assert.JSONEq(t, neutronErrorBody("ProjectQuotaNotFound", "Quota for project "+project+" could not be found."),
		string(missing))
	assert.JSONEq(t, `{"quota":`+limits(100, 100, 10)+`}`, string(restored))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/floatingip.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1511-L1569
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/l3.py#L113-L117
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L689-L743
func TestNetworkFloatingIPAddressCreateWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	project := tokenProjectID(t, owner)
	admin := issueAdminToken(t, instance, "").ID
	manager := imagePolicyToken(t, instance, project, "manager")
	create := func(token, fields string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, floatingIPsPath,
			fmt.Sprintf(`{"floatingip":{"floating_network_id":%q%s}}`, externalNetworkID, fields), token)
	}

	memberStatus, memberBody := create(owner.Token(), `,"floating_ip_address":"203.0.113.40"`)
	managerStatus, managerBody := create(manager, `,"floating_ip_address":"203.0.113.40"`)
	takenStatus, takenBody := create(admin, `,"floating_ip_address":"203.0.113.40"`)
	outsideStatus, outsideBody := create(admin, `,"floating_ip_address":"198.51.100.4"`)
	subnetStatus, subnetBody := create(admin, `,"floating_ip_address":"198.51.100.4","subnet_id":"`+
		externalSubnetID+`"`)
	invalidStatus, invalidBody := create(admin, `,"floating_ip_address":"not-an-address"`)
	zeroStatus, zeroBody := create(admin, `,"floating_ip_address":"203.0.113.050"`)
	foreignStatus, foreignBody := create(admin, `,"project_id":"`+project+`"`)
	memberForeignStatus, memberForeignBody := create(owner.Token(), `,"project_id":"`+
		issueAdminToken(t, instance, "").Project.ID+`"`)

	assert.Equal(t, http.StatusForbidden, memberStatus)
	assert.JSONEq(t, neutronPolicyRefusal("(rule:create_floatingip and rule:create_floatingip:floating_ip_address)"),
		string(memberBody))
	require.Equal(t, http.StatusCreated, managerStatus, "%s", managerBody)
	assert.Contains(t, string(managerBody), `"floating_ip_address":"203.0.113.40"`)
	assert.Equal(t, http.StatusConflict, takenStatus)
	assert.JSONEq(t, neutronErrorBody("IpAddressAlreadyAllocated",
		"IP address 203.0.113.40 already allocated in subnet "+externalSubnetID), string(takenBody))
	assert.Equal(t, http.StatusBadRequest, outsideStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidIpForNetwork",
		"IP address 198.51.100.4 is not a valid IP for any of the subnets on the specified network."),
		string(outsideBody))
	assert.Equal(t, http.StatusBadRequest, subnetStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidIpForSubnet",
		"IP address 198.51.100.4 is not a valid IP for the specified subnet."), string(subnetBody))
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.JSONEq(t, neutronErrorBody("HTTPBadRequest",
		"Invalid input for floating_ip_address. Reason: 'not-an-address' is not a valid IP address."),
		string(invalidBody))
	assert.Equal(t, http.StatusBadRequest, zeroStatus)
	assert.JSONEq(t, neutronErrorBody("HTTPBadRequest", "Invalid input for floating_ip_address. Reason: "+
		"'203.0.113.050' is not an accepted IP address, '203.0.113.50' is recommended."), string(zeroBody))
	require.Equal(t, http.StatusCreated, foreignStatus, "%s", foreignBody)
	assert.Contains(t, string(foreignBody), `"project_id":"`+project+`"`)
	assert.Equal(t, http.StatusBadRequest, memberForeignStatus)
	assert.JSONEq(t, neutronErrorBody("HTTPBadRequest", "Specifying 'project_id' other than the authenticated project "+
		"in request is not allowed for the current user."),
		string(memberForeignBody))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/router.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py#L146-L176
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_gwmode_db.py#L50-L78
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L29-L42
func TestNetworkRouterEnableSNATWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	gateway := func(snat string) string {
		return fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q,"enable_snat":%s}}}`,
			externalNetworkID, snat)
	}

	memberStatus, memberBody := networkPolicySend(t, instance, http.MethodPost, routersPath, gateway("false"),
		owner.Token())
	invalidStatus, invalidBody := networkPolicySend(t, instance, http.MethodPost, routersPath, gateway(`"maybe"`),
		admin)
	routerID := createPolicyNetworkResource(t, instance, routersPath, gateway(`"off"`), admin)
	_, created := networkPolicySend(t, instance, http.MethodGet, routersPath+"/"+routerID, "", admin)
	resetStatus, reset := networkPolicySend(t, instance, http.MethodPut, routersPath+"/"+routerID,
		fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, externalNetworkID), admin)

	assert.Equal(t, http.StatusForbidden, memberStatus)
	assert.JSONEq(t, neutronPolicyRefusal("(rule:create_router and (rule:create_router:external_gateway_info and "+
		"(rule:create_router:external_gateway_info:network_id and "+
		"rule:create_router:external_gateway_info:enable_snat)))"), string(memberBody))
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.JSONEq(t, neutronErrorBody("InvalidInput",
		"Invalid input for operation: 'maybe' cannot be converted to boolean."), string(invalidBody))
	assert.Contains(t, string(created), `"enable_snat":false`)
	assert.Equal(t, http.StatusOK, resetStatus, "%s", reset)
	assert.Contains(t, string(reset), `"enable_snat":true`)
}
