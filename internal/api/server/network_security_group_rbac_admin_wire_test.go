package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py#L185-L216
func TestAdminSharesAnotherProjectsSecurityGroupWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance).Token()
	provider := authenticateSecond(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	group := createPolicyNetworkResource(t, instance, securityGroupsPath,
		`{"security_group":{"name":"peers"}}`, owner)

	createPolicyNetworkResource(t, instance, rbacPoliciesPath,
		`{"rbac_policy":{"object_type":"security_group","object_id":"`+group+
			`","action":"access_as_shared","target_tenant":"`+tokenProjectID(t, provider)+`"}}`, admin)
	status, body := networkPolicySend(t, instance, http.MethodGet, securityGroupsPath+"/"+group, "", provider.Token())

	assert.Equal(t, http.StatusOK, status, "%s", body)
}
