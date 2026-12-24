package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Neutron finds a port with the caller's context, so another project's port is
// missing before the binding policy or the device owner is checked.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2875-L2901
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L118-L137
func TestPortBindingsHidePortsOfAnotherProjectWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner, second := authenticate(t, instance), authenticateSecond(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	port := func(networkID, deviceOwner string) string {
		return createPolicyNetworkResource(t, instance, portsPath, fmt.Sprintf(
			`{"port":{"network_id":%q,"project_id":%q,"device_owner":%q,"binding:host_id":"sandstack"}}`,
			networkID, tokenProjectID(t, owner), deviceOwner), admin)
	}
	hosted := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, second.Token())

	for _, deviceOwner := range []string{"compute:nova", "network:dhcp"} {
		id := port(fixtureNetworkID, deviceOwner)
		for _, test := range []struct{ method, path, body string }{
			{http.MethodGet, "", ""},
			{http.MethodGet, "/sandstack", ""},
			{http.MethodGet, "/absent", ""},
			{http.MethodPut, "/sandstack", `{"binding":{"host":"sandstack"}}`},
			{http.MethodDelete, "/sandstack", ""},
			{http.MethodPut, "/sandstack/activate", ""},
		} {
			t.Run(deviceOwner+" "+test.method+" "+test.path, func(t *testing.T) {
				status, body := networkPolicySend(t, instance, test.method,
					portsPath+"/"+id+"/bindings"+test.path, test.body, second.Token())

				assert.Equal(t, http.StatusNotFound, status)
				assert.JSONEq(t, neutronError("PortNotFound", "Port "+id+" could not be found."), string(body))
			})
		}
	}

	status, body := networkPolicySend(t, instance, http.MethodGet,
		portsPath+"/"+port(hosted, "compute:nova")+"/bindings", "", second.Token())
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"bindings":[]}`, string(body))
}

// Neutron enforces the policy with the parent group's owner before it reserves
// quota.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L469-L495
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/policy.py#L299-L329
func TestForeignSecurityGroupRefusalPrecedesRuleQuotaWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner, second := authenticate(t, instance), authenticateSecond(t, instance)
	foreign := createPolicyNetworkResource(t, instance, securityGroupsPath,
		`{"security_group":{"name":"foreign"}}`, second.Token())
	status, _, body := request(t, instance, http.MethodPut,
		securityGroupRuleQuotaControlPath(tokenProjectID(t, owner)), `{"limit":0}`,
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	rule := fmt.Sprintf(`{"security_group_id":%q,"direction":"ingress"}`, foreign)

	for _, payload := range []string{
		`{"security_group_rule":` + rule + `}`, `{"security_group_rules":[{"security_group_rule":` + rule + `}]}`,
	} {
		status, body := networkPolicySend(t, instance, http.MethodPost, securityGroupRulesPath, payload, owner.Token())

		assert.Equal(t, http.StatusForbidden, status)
		assert.JSONEq(t, neutronError("PolicyNotAuthorized",
			"rule:create_security_group_rule is disallowed by policy"), string(body))
	}
}
