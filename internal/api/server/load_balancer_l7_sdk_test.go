package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/l7policies"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/listeners"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/loadbalancers"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/pools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesL7PoliciesAndRules(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	listener := caller.listener(t, balancer, 80)
	client, err := openstack.NewLoadBalancerV2(
		authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	pool, err := pools.Create(t.Context(), client, pools.CreateOpts{
		Name: "static", LoadbalancerID: balancer, Protocol: pools.ProtocolHTTP, LBMethod: pools.LBMethodRoundRobin,
	}).Extract()
	require.NoError(t, err)

	policy, err := l7policies.Create(t.Context(), client, l7policies.CreateOpts{
		Name: "moved", ListenerID: listener, Action: l7policies.ActionRedirectPrefix,
		RedirectPrefix: "https://example.com", RedirectHttpCode: 308,
	}).Extract()
	require.NoError(t, err)
	rule, err := l7policies.CreateRule(t.Context(), client, policy.ID, l7policies.CreateRuleOpts{
		RuleType: l7policies.TypeHeader, CompareType: l7policies.CompareTypeEqual, Key: "X-Old", Value: "yes",
	}).Extract()
	require.NoError(t, err)
	noKey := ""
	changedRule, err := l7policies.UpdateRule(t.Context(), client, policy.ID, rule.ID, l7policies.UpdateRuleOpts{
		RuleType: l7policies.TypePath, CompareType: l7policies.CompareTypeStartWith, Value: "/static", Key: &noKey,
	}).Extract()
	require.NoError(t, err)
	noPrefix := ""
	changed, err := l7policies.Update(t.Context(), client, policy.ID, l7policies.UpdateOpts{
		Action: l7policies.ActionRedirectToPool, RedirectPoolID: &pool.ID, RedirectPrefix: &noPrefix,
	}).Extract()
	require.NoError(t, err)
	policyPages, err := l7policies.List(client, l7policies.ListOpts{ListenerID: listener}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := l7policies.ExtractL7Policies(policyPages)
	require.NoError(t, err)
	rulePages, err := l7policies.ListRules(
		client, policy.ID, l7policies.ListRulesOpts{RuleType: l7policies.TypePath}).AllPages(t.Context())
	require.NoError(t, err)
	rules, err := l7policies.ExtractRules(rulePages)
	require.NoError(t, err)
	tree, err := loadbalancers.GetStatuses(t.Context(), client, balancer).Extract()
	require.NoError(t, err)

	assert.EqualValues(t, 308, policy.RedirectHttpCode)
	assert.Equal(t, "PENDING_UPDATE", changedRule.ProvisioningStatus)
	assert.Empty(t, changedRule.Key)
	assert.Equal(t, pool.ID, changed.RedirectPoolID)
	assert.Empty(t, changed.RedirectPrefix)
	assert.Zero(t, changed.RedirectHttpCode)
	require.Len(t, listed, 1)
	assert.Equal(t, "REDIRECT_TO_POOL", listed[0].Action)
	require.Len(t, rules, 1)
	assert.Equal(t, "/static", rules[0].Value)
	require.Len(t, tree.Loadbalancer.Listeners[0].Pools, 1)
	assert.Equal(t, pool.ID, tree.Loadbalancer.Listeners[0].Pools[0].ID)

	err = pools.Delete(t.Context(), client, pool.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict))
	require.NoError(t, l7policies.DeleteRule(t.Context(), client, policy.ID, rule.ID).ExtractErr())
	_, err = l7policies.GetRule(t.Context(), client, policy.ID, rule.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound))
	require.NoError(t, l7policies.Delete(t.Context(), client, policy.ID).ExtractErr())
	_, err = l7policies.Get(t.Context(), client, policy.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound))
}

func TestGophercloudCreatesL7PoliciesWithTheirLoadBalancer(t *testing.T) {
	instance := startLoadBalancerServer(t)
	subnetID := newLoadBalancerCaller(t, instance).subnet(t)
	client, err := openstack.NewLoadBalancerV2(
		authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	created, err := loadbalancers.Create(t.Context(), client, loadbalancers.CreateOpts{
		VipSubnetID: subnetID,
		Listeners: []listeners.CreateOpts{{
			Protocol: listeners.ProtocolHTTP, ProtocolPort: 80,
			L7Policies: []l7policies.CreateOpts{{
				Name: "moved", Action: l7policies.ActionRedirectToURL, RedirectURL: "https://example.com/new",
				Rules: []l7policies.CreateRuleOpts{{
					RuleType: l7policies.TypePath, CompareType: l7policies.CompareTypeRegex, Value: "^/old",
				}},
			}},
		}},
	}).Extract()
	require.NoError(t, err)

	require.Len(t, created.Listeners, 1)
	require.Len(t, created.Listeners[0].L7Policies, 1)
	policy := created.Listeners[0].L7Policies[0]
	assert.Equal(t, "https://example.com/new", policy.RedirectURL)
	require.Len(t, policy.Rules, 1)
	assert.Equal(t, "^/old", policy.Rules[0].Value)
}
