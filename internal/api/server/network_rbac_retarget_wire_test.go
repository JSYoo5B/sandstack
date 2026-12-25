package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/rbac_db_mixin.py#L74-L96
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py#L228-L263
func TestRetargetingAPolicyOnAForeignObjectIsRefusedWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance).Token()
	member := createControlFixture(t, instance,
		fixtureSpec{username: "admin-member", password: "secret", project: "spare"})
	admin := issueAdminToken(t, instance, "")
	status, body := keystoneRequest(t, instance, admin.ID, http.MethodPut,
		"/projects/"+admin.Project.ID+"/users/"+member.UserID+"/roles/"+memberRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	options := authOptions(instance)
	options.Username, options.Password = "admin-member", "secret"
	options.Scope = &gophercloud.AuthScope{ProjectID: admin.Project.ID}
	provider, err := openstack.AuthenticatedClient(t.Context(), options)
	require.NoError(t, err)

	const notOwned = "Only admins can manipulate policies on objects they do not own"
	for _, object := range []struct{ kind, path, body, detail string }{
		// Neutron reads the network with the caller's rights before it compares owners.
		// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L279-L289
		{"network", networksPath, `{"network":{}}`, "Network %s could not be found."},
		{"security_group", securityGroupsPath, `{"security_group":{"name":"peers"}}`, notOwned},
		{"address_scope", addressScopesPath, `{"address_scope":{"ip_version":4}}`, notOwned},
	} {
		id := createPolicyNetworkResource(t, instance, object.path, object.body, owner)
		shared := createPolicyNetworkResource(t, instance, rbacPoliciesPath,
			`{"rbac_policy":{"object_type":"`+object.kind+`","object_id":"`+id+
				`","action":"access_as_shared","target_tenant":"`+member.ProjectID+`"}}`, admin.ID)

		status, body := networkPolicySend(t, instance, http.MethodPut, rbacPoliciesPath+"/"+shared,
			`{"rbac_policy":{"target_tenant":"`+admin.Project.ID+`"}}`, provider.Token())

		assert.Equal(t, http.StatusConflict, status, object.kind)
		assert.JSONEq(t, neutronError("RbacPolicyInUse", "RBAC policy on object "+id+
			" cannot be removed because other objects depend on it.\nDetails: "+
			strings.ReplaceAll(object.detail, "%s", id)), string(body), object.kind)
	}
}
