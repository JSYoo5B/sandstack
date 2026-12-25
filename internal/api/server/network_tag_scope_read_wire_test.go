package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L205-L225
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/network.py#L266-L282
// https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/policy.py#L311-L325
func TestNetworkTagReadsRequireProjectScopeWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	create := func(path, body string) string {
		return createPolicyNetworkResource(t, f.instance, path, body, f.admin)
	}
	private := create(networksPath, `{"network":{}}`)
	subnet := create(subnetsPath, `{"subnet":{"network_id":"`+private+`","cidr":"10.40.0.0/24","ip_version":4}}`)
	resources := map[string]string{
		networksPath + "/" + private:    "network",
		networksPath + "/" + f.external: "network",
		subnetsPath + "/" + subnet:      "subnet",
	}
	for path := range resources {
		status, data := f.send(t, http.MethodPut, path+"/tags/secret", "", f.admin)
		require.Equal(t, http.StatusCreated, status, data)
	}

	for scope, token := range map[string]string{
		"domain": issueDomainRoleToken(t, f.instance, "network-tag-domain-admin", adminRoleID),
		"system": issueAdminToken(t, f.instance, `{"scope":"system"}`).ID,
	} {
		for path, kind := range resources {
			for _, tags := range []string{"/tags", "/tags/secret", "/tags/missing"} {
				status, data := f.send(t, http.MethodGet, path+tags, "", token)

				assert.Equal(t, http.StatusForbidden, status, "%s %s", scope, path+tags)
				assert.JSONEq(t, `{"NeutronError":{"type":"InvalidScope","message":"rule:get_`+kind+
					`:tags requires a scope of ['project'], request was made with `+scope+` scope.","detail":""}}`, data)
			}
		}
		status, data := f.send(t, http.MethodGet, networksPath+"/"+unknownSchedulerID+"/tags", "", token)
		assert.Equal(t, http.StatusInternalServerError, status, data)
	}

	unscoped := unscopedNetworkClient(t, f.instance.URL).Token()
	status, data := f.send(t, http.MethodGet, networksPath+"/"+f.external+"/tags", "", unscoped)
	require.Equal(t, http.StatusForbidden, status, data)
	assert.JSONEq(t, `{"NeutronError":{"type":"PolicyNotAuthorized",`+
		`"message":"rule:get_network:tags is disallowed by policy","detail":""}}`, data)
}
