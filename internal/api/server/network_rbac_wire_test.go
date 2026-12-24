package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rbacPoliciesPath = networkPath + "/v2.0/rbac-policies"

type wireNeutronError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Detail  string `json:"detail"`
}

type rbacWireFixture struct {
	send          func(method, path, body string, headers map[string]string, want int) []byte
	owner         map[string]string
	target        map[string]string
	ownerProject  string
	targetProject string
	networkID     string
}

func newRBACWireFixture(t *testing.T) rbacWireFixture {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	fixture := rbacWireFixture{
		owner:         map[string]string{"X-Auth-Token": primary.Token()},
		target:        map[string]string{"X-Auth-Token": second.Token()},
		ownerProject:  routerProjectID(t, primary),
		targetProject: routerProjectID(t, second),
	}
	fixture.send = func(method, path, body string, headers map[string]string, want int) []byte {
		t.Helper()
		status, _, data := request(t, instance, method, path, body, headers)
		require.Equal(t, want, status, "%s %s: %s", method, path, data)
		return data
	}
	var created struct {
		Network struct {
			ID string `json:"id"`
		} `json:"network"`
	}
	require.NoError(t, json.Unmarshal(fixture.send(http.MethodPost, networksPath,
		`{"network":{"name":"rbac-wire"}}`, fixture.owner, http.StatusCreated), &created))
	fixture.send(http.MethodPost, networkPath+"/v2.0/subnets", fmt.Sprintf(
		`{"subnet":{"network_id":%q,"ip_version":4,"cidr":"203.0.113.0/28"}}`, created.Network.ID),
		fixture.owner, http.StatusCreated)
	fixture.networkID = created.Network.ID
	return fixture
}

func (f rbacWireFixture) sharePayload(target string) string {
	return fmt.Sprintf(`{"rbac_policy":{"object_type":"network","object_id":%q,`+
		`"target_tenant":%q,"action":"access_as_shared"}}`, f.networkID, target)
}

func decodeNeutronError(t *testing.T, body []byte) wireNeutronError {
	t.Helper()
	var response struct {
		Error wireNeutronError `json:"NeutronError"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	return response.Error
}

func networkSharedFlag(t *testing.T, body []byte) bool {
	t.Helper()
	var response struct {
		Network struct {
			Shared *bool `json:"shared"`
		} `json:"network"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	require.NotNil(t, response.Network.Shared)
	return *response.Network.Shared
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/extensions/rbac.py#L79-L116
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_mixin.py#L65-L72
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_common.py#L343-L357
func TestNeutronRBACPolicyLifecycleWire(t *testing.T) {
	f := newRBACWireFixture(t)
	payload := fmt.Sprintf(`{"rbac_policy":{"object_type":" NETWORK ","object_id":%q,`+
		`"target_tenant":%q,"action":"access_as_shared","project_id":%q}}`,
		f.networkID, f.targetProject, f.ownerProject)

	createdBody := f.send(http.MethodPost, rbacPoliciesPath, payload, f.owner, http.StatusCreated)

	var created struct {
		RBACPolicy map[string]string `json:"rbac_policy"`
	}
	require.NoError(t, json.Unmarshal(createdBody, &created))
	policyID := created.RBACPolicy["id"]
	assert.Regexp(t, `^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`, policyID)
	assert.Equal(t, map[string]string{
		"id":            policyID,
		"project_id":    f.ownerProject,
		"tenant_id":     f.ownerProject,
		"object_type":   "network",
		"object_id":     f.networkID,
		"target_tenant": f.targetProject,
		"action":        "access_as_shared",
	}, created.RBACPolicy)
	assert.JSONEq(t, string(createdBody), string(f.send(http.MethodGet,
		rbacPoliciesPath+"/"+policyID, "", f.owner, http.StatusOK)))
	assert.JSONEq(t, fmt.Sprintf(`{"rbac_policies":[%s]}`, mustField(t, createdBody, "rbac_policy")),
		string(f.send(http.MethodGet, rbacPoliciesPath+"?object_type=Network&target_tenant="+f.targetProject+
			"&limit=1&marker=unknown", "", f.owner, http.StatusOK)))
	assert.JSONEq(t, `{"rbac_policies":[]}`, string(f.send(http.MethodGet,
		rbacPoliciesPath+"?object_type=qos_policy", "", f.owner, http.StatusOK)))
	assert.JSONEq(t, `{"rbac_policies":[]}`, string(f.send(http.MethodGet,
		rbacPoliciesPath+"?target_tenant=", "", f.owner, http.StatusOK)))
	assert.JSONEq(t, `{"rbac_policies":[]}`, string(f.send(http.MethodGet,
		rbacPoliciesPath, "", f.target, http.StatusOK)))
	assert.True(t, networkSharedFlag(t, f.send(http.MethodGet, networksPath+"/"+f.networkID,
		"", f.target, http.StatusOK)))
	assert.False(t, networkSharedFlag(t, f.send(http.MethodGet, networksPath+"/"+f.networkID,
		"", f.owner, http.StatusOK)))

	assert.Equal(t, wireNeutronError{
		Type: "HTTPBadRequest", Message: "Unable to find 'rbac_policy' in request body",
	}, decodeNeutronError(t, f.send(http.MethodPut, rbacPoliciesPath+"/"+policyID,
		`{"rbac_policies":[{"target_tenant":"*"}]}`, f.owner, http.StatusBadRequest)))

	updated := f.send(http.MethodPut, rbacPoliciesPath+"/"+policyID,
		fmt.Sprintf(`{"rbac_policy":{"target_tenant":%q}}`, rbacThirdProjectID), f.owner, http.StatusOK)

	var moved struct {
		RBACPolicy map[string]string `json:"rbac_policy"`
	}
	require.NoError(t, json.Unmarshal(updated, &moved))
	assert.Equal(t, rbacThirdProjectID, moved.RBACPolicy["target_tenant"])
	f.send(http.MethodGet, networksPath+"/"+f.networkID, "", f.target, http.StatusNotFound)

	deleted := f.send(http.MethodDelete, rbacPoliciesPath+"/"+policyID, "", f.owner, http.StatusNoContent)

	assert.Empty(t, deleted)
	missing := decodeNeutronError(t, f.send(http.MethodGet, rbacPoliciesPath+"/"+policyID,
		"", f.owner, http.StatusNotFound))
	assert.Equal(t, wireNeutronError{
		Type:    "RbacPolicyNotFound",
		Message: fmt.Sprintf("RBAC policy of type unknown with ID %s not found", policyID),
	}, missing)
}

func mustField(t *testing.T, body []byte, field string) string {
	t.Helper()
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &fields))
	require.Contains(t, fields, field)
	return string(fields[field])
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_mixin.py#L98-L118
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/extensions/rbac.py#L35-L37
// https://github.com/openstack/neutron-lib/blob/230215ce9823bcc4fec68adaf4863fed831d6bb4/neutron_lib/exceptions/__init__.py#L647-L649
func TestNeutronRBACPolicyInUseWire(t *testing.T) {
	f := newRBACWireFixture(t)
	var created struct {
		RBACPolicy struct {
			ID string `json:"id"`
		} `json:"rbac_policy"`
	}
	require.NoError(t, json.Unmarshal(f.send(http.MethodPost, rbacPoliciesPath,
		f.sharePayload(f.targetProject), f.owner, http.StatusCreated), &created))
	policyPath := rbacPoliciesPath + "/" + created.RBACPolicy.ID
	var port struct {
		Port struct {
			ID        string `json:"id"`
			ProjectID string `json:"project_id"`
		} `json:"port"`
	}
	require.NoError(t, json.Unmarshal(f.send(http.MethodPost, networkPath+"/v2.0/ports",
		fmt.Sprintf(`{"port":{"network_id":%q}}`, f.networkID), f.target, http.StatusCreated), &port))
	require.Equal(t, f.targetProject, port.Port.ProjectID)
	expected := wireNeutronError{
		Type: "RbacPolicyInUse",
		Message: fmt.Sprintf("RBAC policy on object %s cannot be removed because other objects depend on it.\n"+
			"Details: Unable to reconfigure sharing settings for network %s. Multiple projects are using it.",
			f.networkID, f.networkID),
	}

	deleteBody := f.send(http.MethodDelete, policyPath, "", f.owner, http.StatusConflict)
	updateBody := f.send(http.MethodPut, policyPath,
		fmt.Sprintf(`{"rbac_policy":{"target_tenant":%q}}`, rbacThirdProjectID), f.owner, http.StatusConflict)

	assert.Equal(t, expected, decodeNeutronError(t, deleteBody))
	assert.Equal(t, expected, decodeNeutronError(t, updateBody))
	f.send(http.MethodGet, policyPath, "", f.owner, http.StatusOK)
	f.send(http.MethodPut, policyPath,
		fmt.Sprintf(`{"rbac_policy":{"target_tenant":%q}}`, f.targetProject), f.owner, http.StatusOK)

	f.send(http.MethodDelete, networkPath+"/v2.0/ports/"+port.Port.ID, "", f.target, http.StatusNoContent)

	f.send(http.MethodDelete, policyPath, "", f.owner, http.StatusNoContent)
	f.send(http.MethodGet, networksPath+"/"+f.networkID, "", f.target, http.StatusNotFound)
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/conf/policies/rbac.py#L28-L139
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/policy.py#L200-L252
// https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/policy.py#L298-L308
func TestNeutronRBACPolicyAuthorizationWire(t *testing.T) {
	f := newRBACWireFixture(t)
	createRule := "((((rule:create_rbac_policy and rule:create_rbac_policy:object_type) and " +
		"rule:create_rbac_policy:object_id) and rule:create_rbac_policy:target_tenant) and " +
		"rule:create_rbac_policy:action) is disallowed by policy"
	external := fmt.Sprintf(`{"rbac_policy":{"object_type":"network","object_id":%q,`+
		`"target_tenant":%q,"action":"access_as_external"}}`, f.networkID, f.targetProject)

	wildcardBody := f.send(http.MethodPost, rbacPoliciesPath, f.sharePayload("*"), f.owner, http.StatusForbidden)
	externalBody := f.send(http.MethodPost, rbacPoliciesPath, external, f.owner, http.StatusForbidden)

	assert.Equal(t, wireNeutronError{Type: "PolicyNotAuthorized", Message: createRule},
		decodeNeutronError(t, wildcardBody))
	assert.Equal(t, wireNeutronError{Type: "PolicyNotAuthorized", Message: createRule},
		decodeNeutronError(t, externalBody))

	var created struct {
		RBACPolicy struct {
			ID string `json:"id"`
		} `json:"rbac_policy"`
	}
	require.NoError(t, json.Unmarshal(f.send(http.MethodPost, rbacPoliciesPath,
		f.sharePayload(f.targetProject), f.owner, http.StatusCreated), &created))
	policyPath := rbacPoliciesPath + "/" + created.RBACPolicy.ID

	updateBody := f.send(http.MethodPut, policyPath, `{"rbac_policy":{"target_tenant":"*"}}`,
		f.owner, http.StatusForbidden)
	foreignUpdate := f.send(http.MethodPut, policyPath,
		fmt.Sprintf(`{"rbac_policy":{"target_tenant":%q}}`, rbacThirdProjectID), f.target, http.StatusNotFound)
	foreignDelete := f.send(http.MethodDelete, policyPath, "", f.target, http.StatusNotFound)
	foreignCreate := f.send(http.MethodPost, rbacPoliciesPath, f.sharePayload(rbacThirdProjectID),
		f.target, http.StatusBadRequest)
	duplicate := f.send(http.MethodPost, rbacPoliciesPath, f.sharePayload(f.targetProject),
		f.owner, http.StatusConflict)

	assert.Equal(t, wireNeutronError{
		Type:    "PolicyNotAuthorized",
		Message: "(rule:update_rbac_policy and rule:update_rbac_policy:target_tenant) is disallowed by policy",
	}, decodeNeutronError(t, updateBody))
	assert.Equal(t, "RbacPolicyNotFound", decodeNeutronError(t, foreignUpdate).Type)
	assert.Equal(t, "RbacPolicyNotFound", decodeNeutronError(t, foreignDelete).Type)
	assert.Equal(t, wireNeutronError{
		Type:    "InvalidInput",
		Message: "Invalid input for operation: Only admins can manipulate policies on networks they do not own.",
	}, decodeNeutronError(t, foreignCreate))
	assert.Equal(t, wireNeutronError{
		Type:    "DuplicateRbacPolicy",
		Message: "An RBAC policy already exists with those values.",
	}, decodeNeutronError(t, duplicate))
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/extensions/rbac.py#L49-L76
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_models.py#L68-L74
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_models.py#L101-L107
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/api/v2/base.py#L711-L775
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/api/api_common.py#L77-L118
// https://github.com/openstack/neutron-lib/blob/230215ce9823bcc4fec68adaf4863fed831d6bb4/neutron_lib/api/attributes.py#L164-L237
func TestNeutronRBACPolicyValidationWire(t *testing.T) {
	f := newRBACWireFixture(t)
	const unknownNetwork = "8c6e0f4a-1b2d-4e3f-9a8b-7c6d5e4f3a2b"
	policy := func(fields string) string { return `{"rbac_policy":{` + fields + `}}` }
	valid := func(extra string) string {
		return policy(fmt.Sprintf(`"object_type":"network","object_id":%q,"target_tenant":%q,"action":"access_as_shared"%s`,
			f.networkID, f.targetProject, extra))
	}
	cases := []struct {
		name    string
		method  string
		path    string
		body    string
		status  int
		failure wireNeutronError
	}{
		{"unknown attribute", http.MethodPost, rbacPoliciesPath, valid(`,"target_project":"x","b":1`),
			http.StatusBadRequest, wireNeutronError{Type: "HTTPBadRequest",
				Message: "Unrecognized attribute(s) 'b, target_project'"}},
		{"id", http.MethodPost, rbacPoliciesPath, valid(`,"id":"x"`),
			http.StatusBadRequest, wireNeutronError{Type: "HTTPBadRequest",
				Message: "Attribute 'id' not allowed in POST"}},
		{"missing action", http.MethodPost, rbacPoliciesPath,
			policy(fmt.Sprintf(`"object_type":"network","object_id":%q,"target_tenant":%q`, f.networkID, f.targetProject)),
			http.StatusBadRequest, wireNeutronError{Type: "HTTPBadRequest",
				Message: "Failed to parse request. Required attribute 'action' not specified"}},
		{"foreign owner", http.MethodPost, rbacPoliciesPath, valid(`,"tenant_id":"` + rbacThirdProjectID + `"`),
			http.StatusBadRequest, wireNeutronError{Type: "HTTPBadRequest",
				Message: "Specifying 'project_id' other than the authenticated project in request is not allowed " +
					"for the current user."}},
		{"invalid type", http.MethodPost, rbacPoliciesPath,
			policy(fmt.Sprintf(`"object_type":"port","object_id":%q,"target_tenant":%q,"action":"access_as_shared"`,
				f.networkID, f.targetProject)),
			http.StatusBadRequest, wireNeutronError{Type: "InvalidInput",
				Message: "Invalid input for operation: 'port' is not a valid RBAC object type."}},
		{"invalid object", http.MethodPost, rbacPoliciesPath,
			policy(fmt.Sprintf(`"object_type":"network","object_id":"net","target_tenant":%q,"action":"access_as_shared"`,
				f.targetProject)),
			http.StatusBadRequest, wireNeutronError{Type: "HTTPBadRequest",
				Message: "Invalid input for object_id. Reason: 'net' is not a valid UUID."}},
		{"invalid target", http.MethodPost, rbacPoliciesPath, f.sharePayload("second-test-project"),
			http.StatusBadRequest, wireNeutronError{Type: "InvalidInput",
				Message: "Invalid input for operation: 'second-test-project' is not a valid target project ID; " +
					"expected a UUID or '*'."}},
		{"invalid action", http.MethodPost, rbacPoliciesPath,
			policy(fmt.Sprintf(`"object_type":"network","object_id":%q,"target_tenant":%q,"action":"access_as_readonly"`,
				f.networkID, f.targetProject)),
			http.StatusBadRequest, wireNeutronError{Type: "InvalidActionForType",
				Message: "Invalid action 'access_as_readonly' for object type 'network'. " +
					"Valid actions: ('access_as_shared', 'access_as_external')"}},
		{"invalid action on unknown network", http.MethodPost, rbacPoliciesPath,
			policy(fmt.Sprintf(`"object_type":"network","object_id":%q,"target_tenant":%q,"action":"zz"`,
				unknownNetwork, f.targetProject)),
			http.StatusBadRequest, wireNeutronError{Type: "InvalidActionForType",
				Message: "Invalid action 'zz' for object type 'network'. " +
					"Valid actions: ('access_as_shared', 'access_as_external')"}},
		{"unknown network", http.MethodPost, rbacPoliciesPath,
			policy(fmt.Sprintf(`"object_type":"network","object_id":%q,"target_tenant":%q,"action":"access_as_shared"`,
				unknownNetwork, f.targetProject)),
			http.StatusBadRequest, wireNeutronError{Type: "InvalidInput",
				Message: "Invalid input for operation: Network " + unknownNetwork + " could not be found."}},
		{"invalid filter", http.MethodGet, rbacPoliciesPath + "?tags=a&shared=true&action=x", "",
			http.StatusBadRequest, wireNeutronError{Type: "HTTPBadRequest",
				Message: "['tags', 'shared'] is invalid attribute for filtering"}},
		{"invalid type filter", http.MethodGet, rbacPoliciesPath + "?object_type=port", "",
			http.StatusBadRequest, wireNeutronError{Type: "InvalidInput",
				Message: "Invalid input for operation: 'port' is not a valid RBAC object type."}},
		{"read-only update", http.MethodPut, rbacPoliciesPath + "/" + unknownNetwork,
			policy(`"target_tenant":"*","action":"access_as_shared"`),
			http.StatusBadRequest, wireNeutronError{Type: "HTTPBadRequest",
				Message: "Cannot update read-only attribute action"}},
		{"unknown update", http.MethodPut, rbacPoliciesPath + "/" + unknownNetwork, policy(`"target_tenant":"*"`),
			http.StatusNotFound, wireNeutronError{Type: "RbacPolicyNotFound",
				Message: "RBAC policy of type unknown with ID " + unknownNetwork + " not found"}},
		{"unknown delete", http.MethodDelete, rbacPoliciesPath + "/" + unknownNetwork, "",
			http.StatusNotFound, wireNeutronError{Type: "RbacPolicyNotFound",
				Message: "RBAC policy of type unknown with ID " + unknownNetwork + " not found"}},
	}
	for _, tc := range cases {
		body := f.send(tc.method, tc.path, tc.body, f.owner, tc.status)

		assert.Equal(t, tc.failure, decodeNeutronError(t, body), tc.name)
	}
	assert.JSONEq(t, `{"rbac_policies":[]}`, string(f.send(http.MethodGet, rbacPoliciesPath, "", f.owner, http.StatusOK)))
}
