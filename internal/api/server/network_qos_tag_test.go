package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/policies"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/qos.py
func TestQoSPolicyTagAccessWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	project := tokenProjectID(t, owner)
	manager := imagePolicyToken(t, instance, project, "manager")
	member := imagePolicyToken(t, instance, project, "member")
	other := imagePolicyToken(t, instance, createGrantProject(t, instance, admin, "qos-tags", "default"), "manager")
	ownID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"own"}}`, manager)
	sharedID := createPolicyNetworkResource(t, instance, qosPoliciesPath,
		`{"policy":{"name":"shared","shared":true}}`, admin)
	own := qosPoliciesPath + "/" + ownID
	shared := qosPoliciesPath + "/" + sharedID

	addStatus, added := networkPolicySend(t, instance, http.MethodPut, own+"/tags", `{"tags":["a"]}`, manager)
	memberStatus, refused := networkPolicySend(t, instance, http.MethodPut, own+"/tags/b", "", member)
	_, read := networkPolicySend(t, instance, http.MethodGet, own+"/tags", "", member)
	hiddenStatus, hidden := networkPolicySend(t, instance, http.MethodGet, own+"/tags", "", other)
	sharedStatus, _ := networkPolicySend(t, instance, http.MethodGet, shared+"/tags", "", other)
	writeStatus, _ := networkPolicySend(t, instance, http.MethodPut, shared+"/tags/b", "", other)
	_, matched := networkPolicySend(t, instance, http.MethodGet, qosPoliciesPath+"?tags=a", "", manager)
	_, unmatched := networkPolicySend(t, instance, http.MethodGet, qosPoliciesPath+"?not-tags=a", "", manager)

	require.Equal(t, http.StatusOK, addStatus, "%s", added)
	assert.Equal(t, http.StatusForbidden, memberStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:update_policy:tags"), string(refused))
	assert.JSONEq(t, `{"tags":["a"]}`, string(read))
	assert.Equal(t, http.StatusForbidden, hiddenStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:get_policy:tags"), string(hidden))
	assert.Equal(t, http.StatusOK, sharedStatus)
	assert.Equal(t, http.StatusForbidden, writeStatus)
	assert.Equal(t, []string{ownID}, listedIDs(t, matched, "policies"))
	assert.Equal(t, []string{sharedID}, listedIDs(t, unmatched, "policies"))
}

func TestGophercloudTagsQoSPolicies(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	policy, err := policies.Create(ctx, client, policies.CreateOpts{Name: "tagged"}).Extract()
	require.NoError(t, err)

	replaced, err := attributestags.ReplaceAll(ctx, client, "qos/policies", policy.ID,
		attributestags.ReplaceAllOpts{Tags: []string{"web"}}).Extract()
	require.NoError(t, err)
	require.NoError(t, attributestags.Add(ctx, client, "qos/policies", policy.ID, "db").ExtractErr())
	shown, err := policies.Get(ctx, client, policy.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, []string{"web"}, replaced)
	assert.Equal(t, []string{"db", "web"}, shown.Tags)
	assert.Equal(t, policy.RevisionNumber+2, shown.RevisionNumber)
}
