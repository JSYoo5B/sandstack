package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type externalPolicyView struct {
	ID           string `json:"id"`
	ObjectID     string `json:"object_id"`
	TargetTenant string `json:"target_tenant"`
	Action       string `json:"action"`
}

func externalPolicies(t *testing.T, body []byte, networkID string) []externalPolicyView {
	t.Helper()
	var listed struct {
		Policies []externalPolicyView `json:"rbac_policies"`
	}
	require.NoError(t, json.Unmarshal(body, &listed), "%s", body)
	policies := []externalPolicyView{}
	for _, policy := range listed.Policies {
		if policy.ObjectID == networkID && policy.Action == "access_as_external" {
			policies = append(policies, policy)
		}
	}
	return policies
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/external_net_db.py#L104-L257
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/rbac.py
func TestNetworkExternalRBACWire(t *testing.T) {
	instance := startServer(t, "")
	clearNetworkDefaults(t, instance)
	owner := authenticate(t, instance)
	ownerProject := tokenProjectID(t, owner)
	admin := issueAdminToken(t, instance, "").ID
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"transit"}}`, admin)
	createPolicyNetworkResource(t, instance, networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+networkID+`","cidr":"198.51.100.0/24","ip_version":4}}`, admin)
	policyID := createPolicyNetworkResource(t, instance, rbacPoliciesPath, `{"rbac_policy":{"object_type":"network",`+
		`"object_id":"`+networkID+`","action":"access_as_external","target_tenant":"`+ownerProject+`"}}`, admin)
	routerID := createPolicyNetworkResource(t, instance, routersPath,
		`{"router":{"external_gateway_info":{"network_id":"`+networkID+`"}}}`, owner.Token())
	path := networksPath + "/" + networkID

	_, shown := networkPolicySend(t, instance, http.MethodGet, path, "", owner.Token())
	_, listed := networkPolicySend(t, instance, http.MethodGet, rbacPoliciesPath, "", admin)
	inUseStatus, inUse := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+policyID, "", admin)
	seededStatus, seeded := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+externalPolicies(t, listed, externalNetworkID)[0].ID, "", admin)
	clearStatus, cleared := networkPolicySend(t, instance, http.MethodPut, routersPath+"/"+routerID,
		`{"router":{"external_gateway_info":{}}}`, owner.Token())
	require.Equal(t, http.StatusOK, clearStatus, "%s", cleared)
	deleteStatus, deleted := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+policyID, "", admin)
	hiddenStatus, _ := networkPolicySend(t, instance, http.MethodGet, path, "", owner.Token())
	_, internal := networkPolicySend(t, instance, http.MethodGet, path, "", admin)

	assert.Equal(t, true, networkField(t, shown, "network", "router:external"))
	assert.Equal(t, []externalPolicyView{{ID: policyID, ObjectID: networkID, TargetTenant: ownerProject,
		Action: "access_as_external"}}, externalPolicies(t, listed, networkID))
	assert.Len(t, externalPolicies(t, listed, externalNetworkID), 1)
	assert.Equal(t, "*", externalPolicies(t, listed, externalNetworkID)[0].TargetTenant)
	detail := "There are routers attached to this network that depend on this policy for access."
	assert.Equal(t, http.StatusConflict, inUseStatus)
	assert.JSONEq(t, neutronErrorBody("RbacPolicyInUse", "RBAC policy on object "+networkID+
		" cannot be removed because other objects depend on it.\nDetails: "+detail), string(inUse))
	assert.Equal(t, http.StatusNoContent, seededStatus, "%s", seeded)
	assert.Equal(t, http.StatusNoContent, deleteStatus, "%s", deleted)
	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.Equal(t, false, networkField(t, internal, "network", "router:external"))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/external_net_db.py#L104-L154
func TestNetworkExternalFlagManagesWildcardPolicyWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	networkID := createPolicyNetworkResource(t, instance, networksPath,
		`{"network":{"router:external":true}}`, admin)
	routerID := createPolicyNetworkResource(t, instance, routersPath,
		`{"router":{"external_gateway_info":{"network_id":"`+networkID+`"}}}`, owner.Token())

	_, external := networkPolicySend(t, instance, http.MethodGet, rbacPoliciesPath, "", admin)
	wildcardStatus, wildcard := networkPolicySend(t, instance, http.MethodDelete,
		rbacPoliciesPath+"/"+externalPolicies(t, external, networkID)[0].ID, "", admin)
	networkPolicySend(t, instance, http.MethodPut, routersPath+"/"+routerID,
		`{"router":{"external_gateway_info":{}}}`, owner.Token())
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+networkID,
		`{"network":{"router:external":false}}`, admin)
	_, internal := networkPolicySend(t, instance, http.MethodGet, rbacPoliciesPath, "", admin)

	require.Len(t, externalPolicies(t, external, networkID), 1)
	assert.Equal(t, "*", externalPolicies(t, external, networkID)[0].TargetTenant)
	assert.Equal(t, http.StatusConflict, wildcardStatus, "%s", wildcard)
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	assert.Empty(t, externalPolicies(t, internal, networkID))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/external_net_db.py#L202-L254
func TestDefaultExternalNetworkWildcardPolicyStaysWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	path := networksPath + "/" + externalNetworkID
	status, body := networkPolicySend(t, instance, http.MethodPut, path, `{"network":{"is_default":true}}`, admin)
	require.Equal(t, http.StatusOK, status, "%s", body)
	_, listed := networkPolicySend(t, instance, http.MethodGet, rbacPoliciesPath, "", admin)
	policyPath := rbacPoliciesPath + "/" + externalPolicies(t, listed, externalNetworkID)[0].ID

	deleteStatus, deleted := networkPolicySend(t, instance, http.MethodDelete, policyPath, "", admin)
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, policyPath,
		`{"rbac_policy":{"target_tenant":"`+tokenProjectID(t, owner)+`"}}`, admin)
	_, network := networkPolicySend(t, instance, http.MethodGet, path, "", admin)

	expected := neutronErrorBody("RbacPolicyInUse", "RBAC policy on object "+externalNetworkID+
		" cannot be removed because other objects depend on it.\n"+
		"Details: Default external networks must be shared to everyone.")
	assert.Equal(t, http.StatusConflict, deleteStatus)
	assert.JSONEq(t, expected, string(deleted))
	assert.Equal(t, http.StatusConflict, updateStatus)
	assert.JSONEq(t, expected, string(updated))
	assert.Equal(t, true, networkField(t, network, "network", "router:external"))
}
