package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py#L122-L134
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/router.py
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/l3_ext_ha_mode.py
func TestRouterFlagPoliciesCountNullWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member := owner.Token()
	reader := imagePolicyToken(t, instance, tokenProjectID(t, owner), "reader")
	admin := issueAdminToken(t, instance, "").ID
	router := routersPath + "/" + createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, member)

	for _, attribute := range []string{"ha", "enable_default_route_bfd", "enable_default_route_ecmp"} {
		body := fmt.Sprintf(`{"router":{%q:null}}`, attribute)

		createStatus, created := networkPolicySend(t, instance, http.MethodPost, routersPath, body, member)
		updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, router, body, member)
		adminStatus, adminBody := networkPolicySend(t, instance, http.MethodPut, router, body, admin)

		if attribute == "ha" {
			assert.Equal(t, http.StatusForbidden, createStatus, "%s", created)
		} else {
			assert.Equal(t, http.StatusCreated, createStatus, "%s", created)
		}
		assert.Equal(t, http.StatusForbidden, updateStatus, "%s", updated)
		var refusal struct{ NeutronError struct{ Message string } }
		require.NoError(t, json.Unmarshal(updated, &refusal))
		assert.Equal(t, fmt.Sprintf("(rule:update_router and rule:update_router:%s) is disallowed by policy",
			attribute), refusal.NeutronError.Message)
		assert.Equal(t, http.StatusOK, adminStatus, "%s", adminBody)
	}

	status, body := networkPolicySend(t, instance, http.MethodPost, routersPath,
		`{"router":{"flavor_id":"missing"}}`, reader)

	assert.Equal(t, http.StatusForbidden, status)
	assert.Contains(t, string(body), "(rule:create_router and rule:create_router:flavor_id)")

	for _, token := range []string{member, admin} {
		createStatus, created := networkPolicySend(t, instance, http.MethodPost, routersPath,
			`{"router":{"external_gateways":null}}`, token)
		updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, router,
			`{"router":{"external_gateways":null}}`, token)

		assert.Equal(t, http.StatusBadRequest, createStatus, "%s", created)
		assert.Contains(t, string(created), "Attribute 'external_gateways' not allowed in POST")
		assert.Equal(t, http.StatusBadRequest, updateStatus, "%s", updated)
		assert.Contains(t, string(updated), "Cannot update read-only attribute external_gateways")
	}
}
