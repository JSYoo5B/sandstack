package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const securityGroupRBACMissingID = "9947aee2-40cd-4321-8879-210d92b34fd9"

// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/securitygroups_db.py#L351-L374
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/security_group.py#L127-L283
// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/security_groups_shared_filtering.py
func TestSecurityGroupRBACReadProjectionAndPolicyWire(t *testing.T) {
	f := newSecurityGroupRBACWireFixture(t)
	before := f.send(t, http.MethodGet, f.groupPath, "", f.owner, http.StatusOK)
	f.send(t, http.MethodPost, rbacPoliciesPath, f.share(f.groupID, f.targetProject, "access_as_shared"),
		f.owner, http.StatusCreated)

	ownerBody := f.send(t, http.MethodGet, f.groupPath, "", f.owner, http.StatusOK)
	targetBody := f.send(t, http.MethodGet, f.groupPath, "", f.target, http.StatusOK)
	assert.JSONEq(t, string(before), string(ownerBody), "sharing does not revise or copy the group")
	ownerGroup, targetGroup := securityGroupRBACObject(t, ownerBody), securityGroupRBACObject(t, targetBody)
	assert.JSONEq(t, "false", string(ownerGroup["shared"]))
	assert.JSONEq(t, "true", string(targetGroup["shared"]))
	delete(ownerGroup, "shared")
	delete(targetGroup, "shared")
	assert.Equal(t, ownerGroup, targetGroup, "ownership, rules, tags and standard attributes stay on the original group")
	assert.JSONEq(t, `{"tags":["shared-pxe"]}`,
		string(f.send(t, http.MethodGet, f.groupPath+"/tags", "", f.target, http.StatusOK)))

	for _, test := range []struct {
		auth  map[string]string
		query string
		count int
	}{
		{f.owner, "shared=false", 1},
		{f.owner, "shared=true", 0},
		{f.target, "shared=true", 1},
		{f.target, "shared=false", 0},
		{f.target, "shared=false&shared=true", 0},
		{f.target, "shared=true&shared=false", 1},
		{f.owner, "shared=true&shared=false", 0},
		{f.owner, "shared=false&shared=true", 1},
	} {
		body := f.send(t, http.MethodGet, securityGroupsPath+"?id="+f.groupID+"&"+test.query,
			"", test.auth, http.StatusOK)
		var listed struct {
			Groups []json.RawMessage `json:"security_groups"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		assert.Len(t, listed.Groups, test.count, test.query)
	}
	badFilter := f.send(t, http.MethodGet, securityGroupsPath+"?shared=maybe", "", f.target, http.StatusBadRequest)
	assert.Equal(t, wireNeutronError{Type: "InvalidInput",
		Message: "Invalid input for operation: 'maybe' cannot be converted to boolean."}, decodeNeutronError(t, badFilter))

	for _, test := range []struct {
		method, body, rule string
	}{
		{http.MethodPut, `{"security_group":{"name":"forbidden rename"}}`, "update_security_group"},
		{http.MethodDelete, "", "delete_security_group"},
	} {
		body := f.send(t, test.method, f.groupPath, test.body, f.target, http.StatusForbidden)
		assert.Equal(t, wireNeutronError{Type: "PolicyNotAuthorized",
			Message: "rule:" + test.rule + " is disallowed by policy"}, decodeNeutronError(t, body))
	}
	assert.JSONEq(t, string(before), string(f.send(t, http.MethodGet, f.groupPath, "", f.owner, http.StatusOK)))

	var embedded []struct {
		ID        string `json:"id"`
		ProjectID string `json:"project_id"`
	}
	require.NoError(t, json.Unmarshal(targetGroup["security_group_rules"], &embedded))
	require.Len(t, embedded, 2)
	for _, rule := range embedded {
		assert.Equal(t, f.ownerProject, rule.ProjectID)
		path := securityGroupRulesPath + "/" + rule.ID
		f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			body := f.send(t, method, path, "", f.target, http.StatusNotFound)
			assert.Equal(t, wireNeutronError{Type: "HTTPNotFound", Message: "The resource could not be found."},
				decodeNeutronError(t, body))
		}
	}
	assert.JSONEq(t, `{"security_group_rules":[]}`,
		string(f.send(t, http.MethodGet, securityGroupRulesPath+"?security_group_id="+f.groupID,
			"", f.target, http.StatusOK)))
	unknown := f.send(t, http.MethodGet, securityGroupRulesPath+"/"+securityGroupRBACMissingID,
		"", f.owner, http.StatusNotFound)
	assert.Equal(t, wireNeutronError{Type: "SecurityGroupRuleNotFound",
		Message: "Security group rule " + securityGroupRBACMissingID + " does not exist"}, decodeNeutronError(t, unknown))
	for _, body := range []string{
		fmt.Sprintf(`{"security_group_rule":{"security_group_id":%q,"direction":"ingress","ethertype":"IPv4"}}`, f.groupID),
		fmt.Sprintf(`{"security_group_rules":[{"security_group_id":%q,"direction":"ingress","ethertype":"IPv4"}]}`, f.groupID),
	} {
		forbiddenRule := f.send(t, http.MethodPost, securityGroupRulesPath, body, f.target, http.StatusForbidden)
		assert.Equal(t, wireNeutronError{Type: "PolicyNotAuthorized",
			Message: "rule:create_security_group_rule is disallowed by policy"}, decodeNeutronError(t, forbiddenRule))
	}
	assert.JSONEq(t, string(before), string(f.send(t, http.MethodGet, f.groupPath, "", f.owner, http.StatusOK)))
}

// Callback process hashes are omitted; these checks retain the source inner diagnostic.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/objects/rbac_db.py#L185-L219
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/rbac_db_models.py#L60-L80
func TestSecurityGroupRBACOwnershipAndActionErrorsWire(t *testing.T) {
	f := newSecurityGroupRBACWireFixture(t)
	missing := f.send(t, http.MethodPost, rbacPoliciesPath,
		f.share(securityGroupRBACMissingID, f.targetProject, "access_as_shared"), f.owner, http.StatusBadRequest)
	assert.Equal(t, wireNeutronError{Type: "InvalidInput",
		Message: "Invalid input for operation: 'NoneType' object is not subscriptable."}, decodeNeutronError(t, missing))
	nonowner := f.send(t, http.MethodPost, rbacPoliciesPath,
		f.share(f.groupID, f.ownerProject, "access_as_shared"), f.target, http.StatusBadRequest)
	assert.Equal(t, wireNeutronError{Type: "InvalidInput",
		Message: "Invalid input for operation: Only admins can manipulate policies on objects they do not own."},
		decodeNeutronError(t, nonowner))
	invalidAction := f.send(t, http.MethodPost, rbacPoliciesPath,
		f.share(f.groupID, f.targetProject, "access_as_readonly"), f.owner, http.StatusBadRequest)
	assert.Equal(t, wireNeutronError{Type: "InvalidActionForType",
		Message: "Invalid action 'access_as_readonly' for object type 'security_group'. Valid actions: ('access_as_shared',)"},
		decodeNeutronError(t, invalidAction))
	external := f.send(t, http.MethodPost, rbacPoliciesPath,
		f.share(f.groupID, f.targetProject, "access_as_external"), f.owner, http.StatusForbidden)
	createRule := "((((rule:create_rbac_policy and rule:create_rbac_policy:object_type) and " +
		"rule:create_rbac_policy:object_id) and rule:create_rbac_policy:target_tenant) and " +
		"rule:create_rbac_policy:action) is disallowed by policy"
	assert.Equal(t, wireNeutronError{Type: "PolicyNotAuthorized", Message: createRule}, decodeNeutronError(t, external))
	assert.JSONEq(t, `{"rbac_policies":[]}`,
		string(f.send(t, http.MethodGet, rbacPoliciesPath+"?object_type=security_group", "", f.owner, http.StatusOK)))
}

// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/quota/resource.py#L34-L55
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/rbac_db_models.py#L83-L99
func TestSecurityGroupRBACQuotaOwnershipAndCascadeWire(t *testing.T) {
	f := newSecurityGroupRBACWireFixture(t)
	f.send(t, http.MethodGet, securityGroupsPath, "", f.target, http.StatusOK)
	f.send(t, http.MethodPut, rbacPolicyQuotaControlPath(f.ownerProject), `{"limit":1}`,
		map[string]string{"X-SandStack-Admin-Token": adminToken}, http.StatusNoContent)
	ownerBefore, targetBefore := f.quota(t, f.owner, f.ownerProject), f.quota(t, f.target, f.targetProject)
	policyBody := f.send(t, http.MethodPost, rbacPoliciesPath,
		f.share(f.groupID, f.targetProject, "access_as_shared"), f.owner, http.StatusCreated)
	var policy struct {
		Policy struct{ ID string } `json:"rbac_policy"`
	}
	require.NoError(t, json.Unmarshal(policyBody, &policy))
	require.NotEmpty(t, policy.Policy.ID)
	ownerAfter := f.quota(t, f.owner, f.ownerProject)
	entry := ownerBefore["rbac_policy"]
	entry.Used++
	ownerBefore["rbac_policy"] = entry
	assert.Equal(t, ownerBefore, ownerAfter, "only the creator's RBAC count changes")
	assert.Equal(t, targetBefore, f.quota(t, f.target, f.targetProject), "sharing copies no groups or rules")
	assert.JSONEq(t, `{"rbac_policies":[]}`,
		string(f.send(t, http.MethodGet, rbacPoliciesPath, "", f.target, http.StatusOK)))

	secondBody := f.send(t, http.MethodPost, securityGroupsPath,
		`{"security_group":{"name":"next-shared-group"}}`, f.owner, http.StatusCreated)
	second := securityGroupRBACObject(t, secondBody)
	var secondID string
	require.NoError(t, json.Unmarshal(second["id"], &secondID))
	over := f.send(t, http.MethodPost, rbacPoliciesPath,
		f.share(secondID, f.targetProject, "access_as_shared"), f.owner, http.StatusConflict)
	assert.Equal(t, wireNeutronError{Type: "OverQuota", Message: "Quota exceeded for resources: ['rbac_policy']."},
		decodeNeutronError(t, over))
	f.send(t, http.MethodDelete, f.groupPath, "", f.owner, http.StatusNoContent)
	f.send(t, http.MethodGet, rbacPoliciesPath+"/"+policy.Policy.ID, "", f.owner, http.StatusNotFound)
	assert.Equal(t, 0, f.quota(t, f.owner, f.ownerProject)["rbac_policy"].Used)
	f.send(t, http.MethodGet, f.groupPath, "", f.target, http.StatusNotFound)
	f.send(t, http.MethodPost, rbacPoliciesPath,
		f.share(secondID, f.targetProject, "access_as_shared"), f.owner, http.StatusCreated)
	assert.Equal(t, 1, f.quota(t, f.owner, f.ownerProject)["rbac_policy"].Used)
	assert.Equal(t, targetBefore, f.quota(t, f.target, f.targetProject))
}

type securityGroupRBACWireFixture struct {
	instance                    *httptest.Server
	owner, target               map[string]string
	ownerProject, targetProject string
	groupID, groupPath          string
}

func newSecurityGroupRBACWireFixture(t *testing.T) securityGroupRBACWireFixture {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	f := securityGroupRBACWireFixture{
		instance: instance,
		owner:    map[string]string{"X-Auth-Token": primary.Token()}, target: map[string]string{"X-Auth-Token": secondary.Token()},
		ownerProject: routerProjectID(t, primary), targetProject: routerProjectID(t, secondary),
	}
	created := f.send(t, http.MethodPost, securityGroupsPath,
		`{"security_group":{"name":"shared-pxe-group"}}`, f.owner, http.StatusCreated)
	group := securityGroupRBACObject(t, created)
	require.NoError(t, json.Unmarshal(group["id"], &f.groupID))
	require.NotEmpty(t, f.groupID)
	f.groupPath = securityGroupsPath + "/" + f.groupID
	f.send(t, http.MethodPut, f.groupPath+"/tags", `{"tags":["shared-pxe"]}`, f.owner, http.StatusOK)
	return f
}

func (f securityGroupRBACWireFixture) share(groupID, target, action string) string {
	return fmt.Sprintf(`{"rbac_policy":{"object_type":"security_group","object_id":%q,`+
		`"target_tenant":%q,"action":%q}}`, groupID, target, action)
}

func (f securityGroupRBACWireFixture) send(
	t *testing.T, method, path, payload string, auth map[string]string, want int,
) []byte {
	t.Helper()
	status, headers, body := request(t, f.instance, method, path, payload, auth)
	require.Equal(t, want, status, "%s %s: %s", method, path, body)
	if status != http.StatusNoContent {
		requireJSON(t, headers)
	}
	if _, authenticated := auth["X-Auth-Token"]; authenticated {
		assert.Equal(t, "no-store", headers.Get("Cache-Control"))
		assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
	}
	return body
}

type securityGroupRBACQuotaEntry struct{ Limit, Used, Reserved int }

func (f securityGroupRBACWireFixture) quota(t *testing.T, auth map[string]string, project string) map[string]securityGroupRBACQuotaEntry {
	t.Helper()
	body := f.send(t, http.MethodGet, quotasPath+"/"+project+"/details", "", auth, http.StatusOK)
	var result struct {
		Quota map[string]securityGroupRBACQuotaEntry `json:"quota"`
	}
	require.NoError(t, json.Unmarshal(body, &result))
	require.NotEmpty(t, result.Quota)
	return result.Quota
}

func securityGroupRBACObject(t *testing.T, body []byte) map[string]json.RawMessage {
	t.Helper()
	var response struct {
		Group map[string]json.RawMessage `json:"security_group"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	require.NotEmpty(t, response.Group)
	return response.Group
}
