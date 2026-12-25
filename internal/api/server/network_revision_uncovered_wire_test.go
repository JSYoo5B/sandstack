package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/revisions/revision_plugin.py#L275-L302
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/flavors_db.py#L94-L223
func TestFlavorsRefuseRevisionMatchingWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	constrained := func(method, path, body string) (int, string) {
		t.Helper()
		status, _, data := request(t, instance, method, path, body,
			map[string]string{"X-Auth-Token": admin, "If-Match": "revision_number=1"})
		return status, string(data)
	}
	profileID := createPolicyNetworkResource(t, instance, serviceProfilesPath,
		`{"service_profile":{"driver":"`+ovnProviderDriver+`"}}`, admin)
	flavorID := createPolicyNetworkResource(t, instance, flavorsPath,
		`{"flavor":{"name":"gold","service_type":"L3_ROUTER_NAT"}}`, admin)
	flavor, profile := flavorsPath+"/"+flavorID, serviceProfilesPath+"/"+profileID
	binding := flavor + "/service_profiles/" + profileID
	refused := func(method, path, subject, body, collection string) {
		t.Helper()
		_, before := networkPolicySend(t, instance, http.MethodGet, subject, "", admin)

		status, data := constrained(method, path, body)

		_, after := networkPolicySend(t, instance, http.MethodGet, subject, "", admin)
		require.Equal(t, http.StatusBadRequest, status, "%s %s: %s", method, path, data)
		assert.JSONEq(t, neutronError("BadRequest", fmt.Sprintf(
			"Bad %s request: Revision matching not supported for this resource.", collection)), data)
		assert.JSONEq(t, string(before), string(after))
	}

	refused(http.MethodPut, profile, profile, `{"service_profile":{"enabled":true}}`, "service_profiles")
	unchangedProfile, _ := constrained(http.MethodPut, profile, `{"service_profile":{}}`)
	refused(http.MethodPut, flavor, flavor, `{"flavor":{"name":"gold"}}`, "flavors")
	unchangedFlavor, _ := constrained(http.MethodPut, flavor, `{"flavor":{}}`)
	status, bound := networkPolicySend(t, instance, http.MethodPost, flavor+"/service_profiles",
		`{"service_profile":{"id":"`+profileID+`"}}`, admin)
	require.Equal(t, http.StatusCreated, status, "%s", bound)
	inUse, _ := constrained(http.MethodDelete, profile, "")
	createPolicyNetworkResource(t, instance, routersPath, `{"router":{"flavor_id":"`+flavorID+`"}}`, admin)
	refused(http.MethodDelete, flavor, flavor, "", "flavors")
	refused(http.MethodDelete, binding, flavor, "", "service_profiles")
	unbindStatus, _ := networkPolicySend(t, instance, http.MethodDelete, binding, "", admin)
	require.Equal(t, http.StatusNoContent, unbindStatus)
	refused(http.MethodDelete, profile, profile, "", "service_profiles")

	assert.Equal(t, http.StatusOK, unchangedProfile)
	assert.Equal(t, http.StatusOK, unchangedFlavor)
	assert.Equal(t, http.StatusConflict, inUse)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/models/securitygroup_default_rules.py#L22-L47
func TestDefaultSecurityGroupRuleDeleteMatchesRevisionWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	rule := defaultRulesPath + "/" + createPolicyNetworkResource(t, instance, defaultRulesPath,
		`{"default_security_group_rule":{"direction":"ingress","protocol":"tcp","port_range_min":22,`+
			`"port_range_max":22,"used_in_default_sg":false,"used_in_non_default_sg":true}}`, admin)
	remove := func(match string) (int, string) {
		status, _, data := request(t, instance, http.MethodDelete, rule, "",
			map[string]string{"X-Auth-Token": admin, "If-Match": match})
		return status, string(data)
	}

	staleStatus, stale := remove("revision_number=7")
	keptStatus, _ := networkPolicySend(t, instance, http.MethodGet, rule, "", admin)
	matchedStatus, _ := remove("revision_number=0")

	assert.Equal(t, http.StatusPreconditionFailed, staleStatus)
	assert.JSONEq(t, neutronError("RevisionNumberConstraintFailed",
		"Constrained to 7, but current revision is 0"), stale)
	assert.Equal(t, http.StatusOK, keptStatus)
	assert.Equal(t, http.StatusNoContent, matchedStatus)
}
