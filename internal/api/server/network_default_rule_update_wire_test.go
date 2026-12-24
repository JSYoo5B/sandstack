package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L632-L692
func TestDefaultSecurityGroupRuleUpdateWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	status, data := networkPolicySend(t, instance, http.MethodGet, defaultRulesPath, "", admin)
	require.Equal(t, http.StatusOK, status, "%s", data)
	existing := defaultRulesPath + "/" + listedIDs(t, data, "default_security_group_rules")[0]
	missing := defaultRulesPath + "/absent"
	const empty = `{"default_security_group_rule":{}}`
	const failure = "Request Failed: internal server error while processing your request."

	for _, test := range []struct {
		path, body, token string
		status            int
		kind, message     string
	}{
		{missing, empty, admin, http.StatusNotFound, "DefaultSecurityGroupRuleNotFound",
			"Default Security Group rule absent does not exist"},
		{existing, empty, admin, http.StatusInternalServerError, "HTTPInternalServerError", failure},
		{missing, `{}`, admin, http.StatusBadRequest, "HTTPBadRequest", "Resource body required"},
		{missing, "", admin, http.StatusBadRequest, "BadRequest", "Bad body request: Invalid format: b''."},
		{missing, `{`, admin, http.StatusBadRequest, "MalformedRequestBody",
			"Malformed request body: Cannot understand JSON."},
		{missing, `{"x":{}}`, admin, http.StatusBadRequest, "HTTPBadRequest",
			"Unable to find 'default_security_group_rule' in request body"},
		{existing, `{"default_security_group_rule":{"description":"x"}}`, admin, http.StatusBadRequest,
			"HTTPBadRequest", "Cannot update read-only attribute description"},
	} {
		status, data := networkPolicySend(t, instance, http.MethodPut, test.path, test.body, test.token)

		assert.Equal(t, test.status, status, "%s %s", test.path, test.body)
		assert.JSONEq(t, neutronError(test.kind, test.message), string(data), "%s %s", test.path, test.body)
	}
	status, data = networkPolicySend(t, instance, http.MethodPut, existing, empty, member)

	var refusal struct {
		Error struct {
			Type string `json:"type"`
		} `json:"NeutronError"`
	}
	require.NoError(t, json.Unmarshal(data, &refusal))
	assert.Equal(t, http.StatusForbidden, status, "%s", data)
	assert.Equal(t, "PolicyNotAuthorized", refusal.Error.Type)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/agent.py#L58-L66
func TestNeutronAgentCreateRefusedWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	agentsURL := agentsPath

	for _, test := range []struct{ body, kind, message string }{
		{`{"agent":{}}`, "BadRequest", "Bad agents request: Agent creation using API is not supported.."},
		{`{"agent":{"host":"x"}}`, "HTTPBadRequest", "Attribute 'host' not allowed in POST"},
		{`{"agent":{"bogus":1}}`, "HTTPBadRequest", "Unrecognized attribute(s) 'bogus'"},
		{`{}`, "HTTPBadRequest", "Resource body required"},
	} {
		status, data := networkPolicySend(t, instance, http.MethodPost, agentsURL, test.body, admin)

		assert.Equal(t, http.StatusBadRequest, status, "%s", test.body)
		assert.JSONEq(t, neutronError(test.kind, test.message), string(data), "%s", test.body)
	}
	status, data := networkPolicySend(t, instance, http.MethodPost, agentsURL, `{"agent":{}}`, member)

	assert.Equal(t, http.StatusForbidden, status, "%s", data)
	assert.Contains(t, string(data), "create_agent")
}
