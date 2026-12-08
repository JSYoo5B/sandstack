package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func rbacPolicyQuotaControlPath(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/rbac-policy-quota"
}

// The override is a SandStack control; the public resource uses normal quota ordering.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/rbac_db_mixin.py#L36-L72
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L438-L446
func TestGophercloudRBACPolicyQuotaControlsNetworkSharingLifecycle(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	owner, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	target, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ownerProject, targetProject := tokenProjectID(t, primary), tokenProjectID(t, secondary)
	firstNetwork, err := networks.Create(t.Context(), owner, networks.CreateOpts{Name: "share first"}).Extract()
	require.NoError(t, err)
	secondNetwork, err := networks.Create(t.Context(), owner, networks.CreateOpts{Name: "share second"}).Extract()
	require.NoError(t, err)
	foreignNetwork, err := networks.Create(t.Context(), target, networks.CreateOpts{Name: "independent owner"}).Extract()
	require.NoError(t, err)
	baseline, err := quotas.GetDetail(t.Context(), owner, ownerProject).Extract()
	require.NoError(t, err)
	require.Equal(t, quotas.QuotaDetail{Limit: 10}, baseline.RBACPolicy)
	otherBaseline, err := quotas.GetDetail(t.Context(), target, targetProject).Extract()
	require.NoError(t, err)
	hidden := func(networkID string) {
		t.Helper()
		_, err := networks.Get(t.Context(), target, networkID).Extract()
		require.Error(t, err)
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	visible := func(networkID string) {
		t.Helper()
		ownerView, err := networks.Get(t.Context(), owner, networkID).Extract()
		require.NoError(t, err)
		targetView, err := networks.Get(t.Context(), target, networkID).Extract()
		require.NoError(t, err)
		expected := *ownerView
		expected.Shared = true
		assert.Equal(t, &expected, targetView)
	}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(method, payload string) {
		t.Helper()
		status, _, body := request(t, instance, method, rbacPolicyQuotaControlPath(ownerProject), payload, admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	share := func(networkID string) *rbacpolicies.RBACPolicy {
		t.Helper()
		policy, err := rbacpolicies.Create(t.Context(), owner, rbacpolicies.CreateOpts{
			ObjectType: "network", ObjectID: networkID,
			TargetTenant: targetProject, Action: rbacpolicies.ActionAccessShared,
		}).Extract()
		require.NoError(t, err)
		return policy
	}
	hidden(firstNetwork.ID)
	hidden(secondNetwork.ID)
	control(http.MethodPut, `{"limit":1}`)
	first := share(firstNetwork.ID)
	visible(firstNetwork.ID)
	hidden(secondNetwork.ID)
	_, err = rbacpolicies.Create(t.Context(), owner, rbacpolicies.CreateOpts{
		ObjectType: "network", ObjectID: secondNetwork.ID,
		TargetTenant: targetProject, Action: rbacpolicies.ActionAccessShared,
	}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	for _, objectID := range []string{secondNetwork.ID, "00000000-0000-4000-8000-000000000000"} {
		status, headers, body := request(t, instance, http.MethodPost, rbacPoliciesPath,
			fmt.Sprintf(`{"rbac_policy":{"object_type":"network","object_id":%q,`+
				`"target_tenant":%q,"action":"access_as_shared"}}`, objectID, targetProject),
			map[string]string{"X-Auth-Token": primary.Token()})
		require.Equal(t, http.StatusConflict, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, `{"NeutronError":{"type":"OverQuota",`+
			`"message":"Quota exceeded for resources: ['rbac_policy'].","detail":""}}`, string(body))
	}
	hidden(secondNetwork.ID)
	secondRead, err := networks.Get(t.Context(), owner, secondNetwork.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, secondNetwork, secondRead)
	policyRead, err := rbacpolicies.Get(t.Context(), owner, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, policyRead)
	assert.Equal(t, []rbacpolicies.RBACPolicy{*first}, listRBACPolicies(t, owner, rbacpolicies.ListOpts{}))
	atCap, err := quotas.GetDetail(t.Context(), owner, ownerProject).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.RBACPolicy = quotas.QuotaDetail{Limit: 1, Used: 1}
	assert.Equal(t, &expected, atCap)
	current, err := quotas.Get(t.Context(), owner, ownerProject).Extract()
	require.NoError(t, err)
	assert.Equal(t, 1, current.RBACPolicy)
	var defaults struct {
		Quota quotas.Quota `json:"quota"`
	}
	_, err = owner.Get(t.Context(), owner.ServiceURL("quotas", ownerProject, "default"), &defaults, nil)
	require.NoError(t, err)
	assert.Equal(t, 10, defaults.Quota.RBACPolicy)
	foreign, err := rbacpolicies.Create(t.Context(), target, rbacpolicies.CreateOpts{
		ObjectType: "network", ObjectID: foreignNetwork.ID,
		TargetTenant: ownerProject, Action: rbacpolicies.ActionAccessShared,
	}).Extract()
	require.NoError(t, err)
	foreignVisible, err := networks.Get(t.Context(), owner, foreignNetwork.ID).Extract()
	require.NoError(t, err)
	assert.True(t, foreignVisible.Shared)
	otherAfter, err := quotas.GetDetail(t.Context(), target, targetProject).Extract()
	require.NoError(t, err)
	otherExpected := *otherBaseline
	otherExpected.RBACPolicy.Used++
	assert.Equal(t, &otherExpected, otherAfter)
	require.NoError(t, rbacpolicies.Delete(t.Context(), owner, first.ID).ExtractErr())
	hidden(firstNetwork.ID)
	freed, err := quotas.GetDetail(t.Context(), owner, ownerProject).Extract()
	require.NoError(t, err)
	assert.Zero(t, freed.RBACPolicy.Used)
	retry := share(secondNetwork.ID)
	visible(secondNetwork.ID)
	control(http.MethodDelete, "")
	restored := share(firstNetwork.ID)
	visible(firstNetwork.ID)
	control(http.MethodPut, `{"limit":-1}`)
	require.NoError(t, rbacpolicies.Delete(t.Context(), owner, restored.ID).ExtractErr())
	unlimited := share(firstNetwork.ID)
	current, err = quotas.Get(t.Context(), owner, ownerProject).Extract()
	require.NoError(t, err)
	assert.Equal(t, -1, current.RBACPolicy)
	for _, id := range []string{retry.ID, unlimited.ID} {
		require.NoError(t, rbacpolicies.Delete(t.Context(), owner, id).ExtractErr())
	}
	require.NoError(t, rbacpolicies.Delete(t.Context(), target, foreign.ID).ExtractErr())
	hidden(firstNetwork.ID)
	hidden(secondNetwork.ID)
	control(http.MethodDelete, "")
	final, err := quotas.GetDetail(t.Context(), owner, ownerProject).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
	assert.Empty(t, listRBACPolicies(t, owner, rbacpolicies.ListOpts{}))
}

func TestRBACPolicyQuotaControlValidationEncodingAndReset(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	encodedID := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	path := rbacPolicyQuotaControlPath(encodedID)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	baseline, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	read := func() *quotas.Quota {
		t.Helper()
		value, err := quotas.Get(t.Context(), client, projectID).Extract()
		require.NoError(t, err)
		return value
	}
	status, _, body := request(t, instance, http.MethodPut, path, `{"limit":0}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	capped := *baseline
	capped.RBACPolicy = 0
	assert.Equal(t, &capped, read())
	for _, payload := range []string{
		`{}`, `{"limit":null}`, `{"limit":1.0}`, `{"limit":-2}`, `{"limit":2147483648}`,
		`{"limit":1,"limit":2}`, `{"limit":1,"extra":0}`, `{"limit":1}` + strings.Repeat(" ", 4096),
	} {
		status, _, body = request(t, instance, http.MethodPut, path, payload, admin)
		require.Equal(t, http.StatusBadRequest, status, "%q: %s", payload, body)
		assert.Equal(t, &capped, read())
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, actor := range []string{"", provider.Token()} {
			status, _, body = request(t, instance, method, rbacPolicyQuotaControlPath("unknown-project"), "{",
				map[string]string{"X-SandStack-Admin-Token": actor})
			require.Equal(t, http.StatusUnauthorized, status, "%s", body)
		}
		for _, id := range []string{"unknown-project", strings.Replace(encodedID, "%", "%25", 1)} {
			status, _, body = request(t, instance, method, rbacPolicyQuotaControlPath(id), "{", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	status, _, body = request(t, instance, http.MethodDelete, path, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, baseline, read())
	status, _, body = request(t, instance, http.MethodPut, path, `{"limit":2147483647}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, 2147483647, read().RBACPolicy)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	provider = authenticate(t, instance)
	client, err = openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID = tokenProjectID(t, provider)
	assert.Equal(t, baseline, read())
}
