package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/rbac_db_mixin.py#L75-L96
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L290-L298
func TestRBACPolicyUpdateNeedsATargetWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	other := createPolicyProject(t, instance, issueAdminToken(t, instance, "").ID, "other")
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	group := createPolicyNetworkResource(t, instance, securityGroupsPath,
		`{"security_group":{"name":"peers"}}`, owner.Token())
	share := func(kind, object, target string) string {
		return rbacPoliciesPath + "/" + createPolicyNetworkResource(t, instance, rbacPoliciesPath,
			`{"rbac_policy":{"object_type":"`+kind+`","object_id":"`+object+
				`","action":"access_as_shared","target_tenant":"`+target+`"}}`, owner.Token())
	}
	const empty = `{"rbac_policy":{}}`

	for object, path := range map[string]string{
		network: share("network", network, other),
		group:   share("security_group", group, other),
	} {
		status, body := networkPolicySend(t, instance, http.MethodPut, path, empty, owner.Token())

		assert.Equal(t, http.StatusConflict, status)
		assert.JSONEq(t, neutronError("RbacPolicyInUse", "RBAC policy on object "+object+
			" cannot be removed because other objects depend on it.\nDetails: 'target_project'"), string(body))
	}

	own, body := networkPolicySend(t, instance, http.MethodPut,
		share("network", network, tokenProjectID(t, owner)), empty, owner.Token())
	require.Equal(t, http.StatusOK, own, "%s", body)
	missing, _ := networkPolicySend(t, instance, http.MethodPut, rbacPoliciesPath+"/"+network, empty, owner.Token())
	assert.Equal(t, http.StatusNotFound, missing)
}
