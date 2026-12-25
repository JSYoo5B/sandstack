package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRefusedExternalNetworkUpdateChangesNothingWire(t *testing.T) {
	instance := startServer(t, "")
	clearNetworkDefaults(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{}}`, admin)
	createPolicyNetworkResource(t, instance, qosPoliciesPath+"/"+policyID+"/packet_rate_limit_rules",
		`{"packet_rate_limit_rule":{"max_kpps":1}}`, admin)
	createPolicyNetworkResource(t, instance, "/network/v2.0/networks",
		`{"network":{"router:external":true,"is_default":true}}`, admin)
	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks", `{"network":{}}`, admin)
	path := "/network/v2.0/networks/" + networkID

	for _, body := range []string{
		`{"network":{"router:external":true,"qos_policy_id":"` + policyID + `"}}`,
		`{"network":{"router:external":true,"is_default":true}}`,
	} {
		status, refused := networkPolicySend(t, instance, http.MethodPut, path, body, admin)
		_, network := networkPolicySend(t, instance, http.MethodGet, path, "", admin)
		_, policies := networkPolicySend(t, instance, http.MethodGet,
			"/network/v2.0/rbac-policies?object_id="+networkID, "", admin)

		require.Equal(t, http.StatusConflict, status, "%s", refused)
		assert.Contains(t, string(network), `"router:external":false`)
		assert.JSONEq(t, `{"rbac_policies":[]}`, string(policies), body)
	}
}
