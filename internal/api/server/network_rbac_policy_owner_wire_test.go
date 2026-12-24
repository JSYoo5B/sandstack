package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/attributes.py#L25-L31
func TestAdministratorCreatesRBACPolicyForAnotherProjectWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token, projectID := provider.Token(), tokenProjectID(t, provider)
	admin := issueAdminToken(t, instance, "").ID
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	policy := func(field, owner, target string) string {
		return fmt.Sprintf(`{"rbac_policy":{%q:%q,"object_type":"network","object_id":%q,"target_tenant":%q,`+
			`"action":"access_as_shared"}}`, field, owner, networkID, target)
	}

	for field, target := range map[string]string{
		"project_id": "0123456789abcdef0123456789abcdef", "tenant_id": "fedcba9876543210fedcba9876543210",
	} {
		status, body := networkPolicySend(t, instance, http.MethodPost, rbacPoliciesPath,
			policy(field, "other", target), token)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.JSONEq(t, neutronError("HTTPBadRequest", "Specifying 'project_id' other than the authenticated "+
			"project in request is not allowed for the current user."), string(body))

		status, body = networkPolicySend(t, instance, http.MethodPost, rbacPoliciesPath,
			policy(field, projectID, target), admin)

		require.Equal(t, http.StatusCreated, status, "%s", body)
		var created struct {
			Policy struct {
				ID        string `json:"id"`
				ProjectID string `json:"project_id"`
			} `json:"rbac_policy"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		assert.Equal(t, projectID, created.Policy.ProjectID)
		status, body = networkPolicySend(t, instance, http.MethodDelete,
			rbacPoliciesPath+"/"+created.Policy.ID, "", token)
		assert.Equal(t, http.StatusNoContent, status, "%s", body)
	}
}
