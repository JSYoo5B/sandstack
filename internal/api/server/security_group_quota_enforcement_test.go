package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func securityGroupQuotaControlPath(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/security-group-quota"
}

func listQuotaSecurityGroups(t *testing.T, client *gophercloud.ServiceClient, projectID string) []groups.SecGroup {
	t.Helper()
	pages, err := groups.List(client, groups.ListOpts{ProjectID: projectID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := groups.ExtractGroups(pages)
	require.NoError(t, err)
	return listed
}

func assertSecurityGroupOverQuota(t *testing.T, status int, headers http.Header, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusConflict, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"OverQuota",`+
		`"message":"Quota exceeded for resources: ['security_group'].","detail":""}}`, string(body))
}

func assertSecurityGroupReservedNameConflict(t *testing.T, status int, headers http.Header, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusConflict, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"SecurityGroupDefaultAlreadyExists",`+
		`"message":"The default security group already exists.","detail":""}}`, string(body))
}

// The override URL is a SandStack control, while generated defaults follow the
// existing implicit initialization path rather than public group creation.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/securitygroups_db.py#L88-L136
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/securitygroups_db.py#L1169-L1205
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/extensions/securitygroup.py#L198-L227
func TestGophercloudEnforcesSecurityGroupQuotaWithRuleCleanup(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	other, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID, otherProject := tokenProjectID(t, primary), tokenProjectID(t, secondary)
	original := listQuotaSecurityGroups(t, client, projectID)
	require.Len(t, original, 1)
	require.Len(t, listQuotaSecurityGroups(t, other, otherProject), 1)
	baseline, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	require.Equal(t, quotas.QuotaDetail{Limit: 10, Used: 1}, baseline.SecurityGroup)
	require.Equal(t, 4, baseline.SecurityGroupRule.Used)
	otherBaseline, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(method, payload string) {
		t.Helper()
		status, _, body := request(t, instance, method, securityGroupQuotaControlPath(projectID), payload, admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	create := func(name string) *groups.SecGroup {
		t.Helper()
		group, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: name, Description: "quota%2F+"}).Extract()
		require.NoError(t, err)
		require.Len(t, group.Rules, 2)
		return group
	}
	control(http.MethodPut, `{"limit":2}`)
	first := create("first explicit")
	_, err = groups.Create(t.Context(), client, groups.CreateOpts{Name: "SDK rejected"}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	status, headers, body := request(t, instance, http.MethodPost, securityGroupsPath,
		`{"security_group":{"name":"wire rejected"}}`, map[string]string{"X-Auth-Token": primary.Token()})
	assertSecurityGroupOverQuota(t, status, headers, body)
	_, err = groups.Create(t.Context(), client, groups.CreateOpts{Name: "default"}).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	status, headers, body = request(t, instance, http.MethodPost, securityGroupsPath,
		`{"security_group":{"name":"default"}}`, map[string]string{"X-Auth-Token": primary.Token()})
	assertSecurityGroupReservedNameConflict(t, status, headers, body)
	expectedGroups := append(append([]groups.SecGroup{}, original...), *first)
	assert.ElementsMatch(t, expectedGroups, listQuotaSecurityGroups(t, client, projectID))
	read, err := groups.Get(t.Context(), client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, read)
	for _, rule := range first.Rules {
		standalone, err := rules.Get(t.Context(), client, rule.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &rule, standalone)
	}
	atCap, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.SecurityGroup = quotas.QuotaDetail{Limit: 2, Used: 2}
	expected.SecurityGroupRule.Used += 2
	assert.Equal(t, &expected, atCap)
	current, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, 2, current.SecurityGroup)
	var defaults struct {
		Quota quotas.Quota `json:"quota"`
	}
	_, err = client.Get(t.Context(), client.ServiceURL("quotas", projectID, "default"), &defaults, nil)
	require.NoError(t, err)
	assert.Equal(t, 10, defaults.Quota.SecurityGroup)
	foreign, err := groups.Create(t.Context(), other, groups.CreateOpts{Name: "independent"}).Extract()
	require.NoError(t, err)
	otherAfter, err := quotas.GetDetail(t.Context(), other, otherProject).Extract()
	require.NoError(t, err)
	otherExpected := *otherBaseline
	otherExpected.SecurityGroup.Used++
	otherExpected.SecurityGroupRule.Used += 2
	assert.Equal(t, &otherExpected, otherAfter)
	require.NoError(t, groups.Delete(t.Context(), client, first.ID).ExtractErr())
	for _, rule := range first.Rules {
		_, err := rules.Get(t.Context(), client, rule.ID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	retry := create("freed slot")
	control(http.MethodDelete, "")
	restored := create("restored default")
	control(http.MethodPut, `{"limit":-1}`)
	unlimited := create("unlimited")
	current, err = quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, -1, current.SecurityGroup)
	for _, id := range []string{retry.ID, restored.ID, unlimited.ID} {
		require.NoError(t, groups.Delete(t.Context(), client, id).ExtractErr())
	}
	require.NoError(t, groups.Delete(t.Context(), other, foreign.ID).ExtractErr())
	control(http.MethodDelete, "")
	final, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
	assert.ElementsMatch(t, original, listQuotaSecurityGroups(t, client, projectID))
}

// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/securitygroups_db.py#L165-L205
func TestGophercloudSecurityGroupQuotaPreservesImplicitDefaultInitialization(t *testing.T) {
	for _, limit := range []int{0, 1} {
		t.Run(fmt.Sprintf("fresh cap %d", limit), func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider := authenticateSecond(t, instance)
			client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
			require.NoError(t, err)
			projectID := tokenProjectID(t, provider)
			baseline, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
			require.NoError(t, err)
			require.Zero(t, baseline.SecurityGroup.Used)
			require.Zero(t, baseline.SecurityGroupRule.Used)
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			status, _, body := request(t, instance, http.MethodPut, securityGroupQuotaControlPath(projectID),
				fmt.Sprintf(`{"limit":%d}`, limit), admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			_, err = quotas.Get(t.Context(), client, projectID).Extract()
			require.NoError(t, err)
			afterRead, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
			require.NoError(t, err)
			assert.Zero(t, afterRead.SecurityGroup.Used)
			assert.Zero(t, afterRead.SecurityGroupRule.Used)
			created, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: "first explicit"}).Extract()
			if limit == 0 {
				require.Error(t, err)
				assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
				_, err = groups.Create(t.Context(), client, groups.CreateOpts{Name: "default"}).Extract()
				require.Error(t, err)
				assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
				status, headers, body := request(t, instance, http.MethodPost, securityGroupsPath,
					`{"security_group":{"name":"default"}}`, map[string]string{"X-Auth-Token": provider.Token()})
				assertSecurityGroupReservedNameConflict(t, status, headers, body)
				stillEmpty, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
				require.NoError(t, err)
				expected := *baseline
				expected.SecurityGroup.Limit = 0
				assert.Equal(t, &expected, stillEmpty)
			} else {
				require.NoError(t, err)
				require.Len(t, created.Rules, 2)
				initialized, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
				require.NoError(t, err)
				expected := *baseline
				expected.SecurityGroup = quotas.QuotaDetail{Limit: 1, Used: 2}
				expected.SecurityGroupRule.Used = 6
				assert.Equal(t, &expected, initialized)
			}
			// Only this list may initialize defaults in the cap-zero case.
			listed := listQuotaSecurityGroups(t, client, projectID)
			expectedCount, expectedRules := 1, 4
			if limit == 1 {
				expectedCount, expectedRules = 2, 6
			}
			require.Len(t, listed, expectedCount)
			totalRules := 0
			for _, group := range listed {
				totalRules += len(group.Rules)
			}
			assert.Equal(t, expectedRules, totalRules)
			_, err = groups.Create(t.Context(), client, groups.CreateOpts{Name: "after defaults"}).Extract()
			require.Error(t, err)
			assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
			assert.ElementsMatch(t, listed, listQuotaSecurityGroups(t, client, projectID))
			final, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
			require.NoError(t, err)
			assert.Equal(t, quotas.QuotaDetail{Limit: limit, Used: expectedCount}, final.SecurityGroup)
			assert.Equal(t, expectedRules, final.SecurityGroupRule.Used)
		})
	}
}

func TestSecurityGroupQuotaControlValidationEncodingAndReset(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	encodedID := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	path := securityGroupQuotaControlPath(encodedID)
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
	capped.SecurityGroup = 0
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
			status, _, body = request(t, instance, method, securityGroupQuotaControlPath("unknown-project"), "{",
				map[string]string{"X-SandStack-Admin-Token": actor})
			require.Equal(t, http.StatusUnauthorized, status, "%s", body)
		}
		for _, id := range []string{"unknown-project", strings.Replace(encodedID, "%", "%25", 1)} {
			status, _, body = request(t, instance, method, securityGroupQuotaControlPath(id), "{", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	status, _, body = request(t, instance, http.MethodDelete, path, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, baseline, read())
	status, _, body = request(t, instance, http.MethodPut, path, `{"limit":2147483647}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, 2147483647, read().SecurityGroup)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	provider = authenticate(t, instance)
	client, err = openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID = tokenProjectID(t, provider)
	assert.Equal(t, baseline, read())
}
