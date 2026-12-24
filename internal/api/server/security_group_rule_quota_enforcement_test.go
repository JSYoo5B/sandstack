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
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func securityGroupRuleQuotaControlPath(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/security-group-rule-quota"
}

func assertSecurityGroupRuleOverQuota(t *testing.T, status int, headers http.Header, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusConflict, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"OverQuota",`+
		`"message":"Quota exceeded for resources: ['security_group_rule'].","detail":""}}`, string(body))
}

func assertSDKSecurityGroupRuleOverQuota(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	assertSecurityGroupRuleOverQuota(t, response.Actual, response.ResponseHeader, response.Body)
}

func quotaIngressRule(groupID string, port int) rules.CreateOpts {
	return rules.CreateOpts{
		SecGroupID: groupID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		Protocol: rules.ProtocolTCP, PortRangeMin: port, PortRangeMax: port,
	}
}

// Override controls are SandStack-specific; public and generated rule writes use
// aggregate native quota checks, including callback failures from default creation.
// https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/db/securitygroups_db.py#L88-L136
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L473-L512
func TestGophercloudEnforcesSecurityGroupRuleQuotaForSingleAndBulkWrites(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	other, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	group, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: "rule quota group"}).Extract()
	require.NoError(t, err)
	require.Len(t, group.Rules, 2)
	foreign, err := groups.Create(t.Context(), other, groups.CreateOpts{Name: "foreign group"}).Extract()
	require.NoError(t, err)
	projectID := tokenProjectID(t, primary)
	baseline, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	require.Equal(t, quotas.QuotaDetail{Limit: 100, Used: 6}, baseline.SecurityGroupRule)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(method, payload string) {
		t.Helper()
		status, _, body := request(t, instance, method, securityGroupRuleQuotaControlPath(projectID), payload, admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	readGroup := func() *groups.SecGroup {
		t.Helper()
		value, err := groups.Get(t.Context(), client, group.ID).Extract()
		require.NoError(t, err)
		return value
	}
	listRules := func() []rules.SecGroupRule {
		t.Helper()
		pages, err := rules.List(client, rules.ListOpts{SecGroupID: group.ID}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := rules.ExtractRules(pages)
		require.NoError(t, err)
		return listed
	}
	control(http.MethodPut, `{"limit":7}`)
	first, err := rules.Create(t.Context(), client, quotaIngressRule(group.ID, 10001)).Extract()
	require.NoError(t, err)
	atCapGroup := readGroup()
	_, err = rules.Create(t.Context(), client, quotaIngressRule(group.ID, 10002)).Extract()
	assertSDKSecurityGroupRuleOverQuota(t, err)
	createIn := func(groupID string) (int, http.Header, []byte) {
		return request(t, instance, http.MethodPost, securityGroupRulesPath,
			fmt.Sprintf(`{"security_group_rule":{"security_group_id":%q,"direction":"ingress",`+
				`"ethertype":"IPv4","protocol":"tcp","port_range_min":10001,"port_range_max":10001}}`, groupID),
			map[string]string{"X-Auth-Token": primary.Token()})
	}
	// The request is also an existing duplicate: quota wins first.
	status, headers, body := createIn(group.ID)
	assertSecurityGroupRuleOverQuota(t, status, headers, body)
	// The policy check looks the group up before the quota check.
	// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L481-L512
	missingStatus, _, _ := createIn("00000000-0000-4000-8000-000000000000")
	assert.Equal(t, http.StatusNotFound, missingStatus)
	foreignStatus, _, _ := createIn(foreign.ID)
	assert.Equal(t, http.StatusForbidden, foreignStatus)
	assert.Equal(t, atCapGroup, readGroup())
	assert.ElementsMatch(t, atCapGroup.Rules, listRules())
	atCap, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.SecurityGroupRule = quotas.QuotaDetail{Limit: 7, Used: 7}
	assert.Equal(t, &expected, atCap)
	current, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, 7, current.SecurityGroupRule)
	var defaults struct {
		Quota quotas.Quota `json:"quota"`
	}
	_, err = client.Get(t.Context(), client.ServiceURL("quotas", projectID, "default"), &defaults, nil)
	require.NoError(t, err)
	assert.Equal(t, 100, defaults.Quota.SecurityGroupRule)
	require.NoError(t, rules.Delete(t.Context(), client, first.ID).ExtractErr())
	retry, err := rules.Create(t.Context(), client, quotaIngressRule(group.ID, 10002)).Extract()
	require.NoError(t, err)
	control(http.MethodPut, `{"limit":8}`)
	beforeBulk := readGroup()
	bulkOptions := []rules.CreateOpts{quotaIngressRule(group.ID, 11001), quotaIngressRule(group.ID, 11002)}
	_, err = rules.CreateBulk(t.Context(), client, bulkOptions).Extract()
	assertSDKSecurityGroupRuleOverQuota(t, err)
	assert.Equal(t, beforeBulk, readGroup())
	assert.ElementsMatch(t, beforeBulk.Rules, listRules())
	afterBulkFailure, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected.SecurityGroupRule.Limit = 8
	assert.Equal(t, &expected, afterBulkFailure)
	require.NoError(t, rules.Delete(t.Context(), client, retry.ID).ExtractErr())
	bulk, err := rules.CreateBulk(t.Context(), client, bulkOptions).Extract()
	require.NoError(t, err)
	require.Len(t, bulk, 2)
	expectedRules := append(append([]rules.SecGroupRule{}, group.Rules...), bulk...)
	assert.ElementsMatch(t, expectedRules, readGroup().Rules)
	assert.ElementsMatch(t, expectedRules, listRules())
	exactFit, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	expected.SecurityGroupRule.Used = 8
	assert.Equal(t, &expected, exactFit)
	for _, rule := range bulk {
		read, err := rules.Get(t.Context(), client, rule.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &rule, read)
		require.NoError(t, rules.Delete(t.Context(), client, rule.ID).ExtractErr())
	}
	control(http.MethodDelete, "")
	final, err := quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
	assert.ElementsMatch(t, group.Rules, readGroup().Rules)
}

func TestGophercloudRuleQuotaGuardsImplicitDefaultsAcrossNetworkRoutes(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	owner, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	target, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, secondary)
	parent, err := networks.Create(t.Context(), owner, networks.CreateOpts{Name: "shared default-rule prerequisite"}).Extract()
	require.NoError(t, err)
	disabled := false
	subnet, err := subnets.Create(t.Context(), owner, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "10.218.93.0/29", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	_, err = rbacpolicies.Create(t.Context(), owner, rbacpolicies.CreateOpts{
		ObjectType: "network", ObjectID: parent.ID,
		TargetTenant: projectID, Action: rbacpolicies.ActionAccessShared,
	}).Extract()
	require.NoError(t, err)
	parent, err = networks.Get(t.Context(), owner, parent.ID).Extract()
	require.NoError(t, err)
	baseline, err := quotas.GetDetail(t.Context(), target, projectID).Extract()
	require.NoError(t, err)
	require.Zero(t, baseline.SecurityGroup.Used)
	require.Zero(t, baseline.SecurityGroupRule.Used)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(limit int) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, securityGroupRuleQuotaControlPath(projectID),
			fmt.Sprintf(`{"limit":%d}`, limit), admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	control(3)
	for _, action := range []struct {
		name string
		run  func() error
	}{
		{"group list", func() error {
			_, err := groups.List(target, groups.ListOpts{}).AllPages(t.Context())
			return err
		}},
		{"rule list", func() error {
			_, err := rules.List(target, nil).AllPages(t.Context())
			return err
		}},
		{"network create", func() error {
			_, err := networks.Create(t.Context(), target, networks.CreateOpts{Name: "no partial network"}).Extract()
			return err
		}},
		{"shared-network port create", func() error {
			_, err := ports.Create(t.Context(), target, ports.CreateOpts{NetworkID: parent.ID}).Extract()
			return err
		}},
	} {
		t.Run(action.name, func(t *testing.T) {
			err := action.run()
			assertSDKSecurityGroupRuleOverQuota(t, err)
			current, err := quotas.GetDetail(t.Context(), target, projectID).Extract()
			require.NoError(t, err)
			expected := *baseline
			expected.SecurityGroupRule.Limit = 3
			assert.Equal(t, &expected, current)
		})
	}
	// The callback error is exposed as OverQuota, without a CallbackFailure wrapper.
	status, headers, body := request(t, instance, http.MethodGet, securityGroupsPath, "",
		map[string]string{"X-Auth-Token": secondary.Token()})
	assertSecurityGroupRuleOverQuota(t, status, headers, body)
	ownerParent, err := networks.Get(t.Context(), owner, parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, ownerParent)
	ownerSubnet, err := subnets.Get(t.Context(), owner, subnet.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, subnet, ownerSubnet)
	control(4)
	_, err = groups.Create(t.Context(), target, groups.CreateOpts{Name: "explicit requires two more"}).Extract()
	assertSDKSecurityGroupRuleOverQuota(t, err)
	persistedDefault, err := quotas.GetDetail(t.Context(), target, projectID).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.SecurityGroup.Used = 1
	expected.SecurityGroupRule = quotas.QuotaDetail{Limit: 4, Used: 4}
	assert.Equal(t, &expected, persistedDefault)
	control(3)
	existing := listQuotaSecurityGroups(t, target, projectID)
	require.Len(t, existing, 1)
	require.Equal(t, "default", existing[0].Name)
	require.Len(t, existing[0].Rules, 4)
	pages, err := rules.List(target, rules.ListOpts{SecGroupID: existing[0].ID}).AllPages(t.Context())
	require.NoError(t, err)
	readRules, err := rules.ExtractRules(pages)
	require.NoError(t, err)
	defaultRead, err := groups.Get(t.Context(), target, existing[0].ID).Extract()
	require.NoError(t, err)
	assert.ElementsMatch(t, defaultRead.Rules, readRules)
	control(6)
	created, err := groups.Create(t.Context(), target, groups.CreateOpts{Name: "explicit retry"}).Extract()
	require.NoError(t, err)
	assert.Len(t, created.Rules, 2)
	final, err := quotas.GetDetail(t.Context(), target, projectID).Extract()
	require.NoError(t, err)
	expected.SecurityGroup.Used = 2
	expected.SecurityGroupRule = quotas.QuotaDetail{Limit: 6, Used: 6}
	assert.Equal(t, &expected, final)
}

func TestSecurityGroupRuleQuotaControlValidationEncodingAndReset(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, provider)
	encodedID := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	path := securityGroupRuleQuotaControlPath(encodedID)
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
	capped.SecurityGroupRule = 0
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
			status, _, body = request(t, instance, method, securityGroupRuleQuotaControlPath("unknown-project"), "{",
				map[string]string{"X-SandStack-Admin-Token": actor})
			require.Equal(t, http.StatusUnauthorized, status, "%s", body)
		}
		for _, id := range []string{"unknown-project", strings.Replace(encodedID, "%", "%25", 1)} {
			status, _, body = request(t, instance, method, securityGroupRuleQuotaControlPath(id), "{", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
		}
	}
	status, _, body = request(t, instance, http.MethodDelete, path, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, baseline, read())
	status, _, body = request(t, instance, http.MethodPut, path, `{"limit":-1}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, -1, read().SecurityGroupRule)
	status, _, body = request(t, instance, http.MethodPut, path, `{"limit":2147483647}`, admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, 2147483647, read().SecurityGroupRule)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	provider = authenticate(t, instance)
	client, err = openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID = tokenProjectID(t, provider)
	assert.Equal(t, baseline, read())
}
