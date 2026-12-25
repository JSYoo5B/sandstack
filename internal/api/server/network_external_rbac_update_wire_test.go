package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Neutron checks who owns the network only when an external policy is created.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/external_net_db.py#L161-L217
func TestExternalRBACPolicyMovesWithoutTheNetworkWire(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	project := tokenProjectID(t, member)
	first := createPolicyProject(t, instance, admin, "first")
	second := createPolicyProject(t, instance, admin, "second")
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, admin)
	policy := func(action string) string {
		return rbacPoliciesPath + "/" + createPolicyNetworkResource(t, instance, rbacPoliciesPath,
			`{"rbac_policy":{"object_type":"network","object_id":"`+network+`","action":"`+action+
				`","target_tenant":"`+first+`","project_id":"`+project+`"}}`, admin)
	}
	external := policy("access_as_external")
	shared := policy("access_as_shared")

	empty, emptyBody := networkPolicySend(t, instance, http.MethodPut, external,
		`{"rbac_policy":{}}`, member.Token())
	moved, movedBody := networkPolicySend(t, instance, http.MethodPut, external,
		`{"rbac_policy":{"target_tenant":"`+second+`"}}`, member.Token())
	refused, refusedBody := networkPolicySend(t, instance, http.MethodPut, shared,
		`{"rbac_policy":{"target_tenant":"`+second+`"}}`, member.Token())

	inUse := "RBAC policy on object " + network +
		" cannot be removed because other objects depend on it.\nDetails: "
	assert.Equal(t, http.StatusConflict, empty)
	assert.JSONEq(t, neutronError("RbacPolicyInUse", inUse+"'target_project'"), string(emptyBody))
	require.Equal(t, http.StatusOK, moved, "%s", movedBody)
	assert.Contains(t, string(movedBody), `"target_tenant":"`+second+`"`)
	assert.Equal(t, http.StatusConflict, refused)
	assert.JSONEq(t, neutronError("RbacPolicyInUse",
		inUse+"Network "+network+" could not be found."), string(refusedBody))
}
