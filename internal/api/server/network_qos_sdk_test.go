package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/external"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/policies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/ruletypes"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/qos/policies/requests.go
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/qos/rules/requests.go
func TestGophercloudManagesQoSPolicies(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()

	first, err := policies.Create(ctx, client, policies.CreateOpts{Name: "a", Shared: true}).Extract()
	require.NoError(t, err)
	second, err := policies.Create(ctx, client, policies.CreateOpts{Name: "b", IsDefault: true}).Extract()
	require.NoError(t, err)
	unset := false
	cleared, err := policies.Update(ctx, client, second.ID, policies.UpdateOpts{IsDefault: &unset}).Extract()
	require.NoError(t, err)
	description := "limited"
	updated, err := policies.Update(ctx, client, first.ID, policies.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)
	rule, err := rules.CreateBandwidthLimitRule(ctx, client, first.ID, rules.CreateBandwidthLimitRuleOpts{
		MaxKBps: 3000, MaxBurstKBps: 300, Direction: "ingress",
	}).ExtractBandwidthLimitRule()
	require.NoError(t, err)
	burst := 0
	changed, err := rules.UpdateBandwidthLimitRule(ctx, client, first.ID, rule.ID,
		rules.UpdateBandwidthLimitRuleOpts{MaxBurstKBps: &burst}).ExtractBandwidthLimitRule()
	require.NoError(t, err)
	got, err := rules.GetBandwidthLimitRule(ctx, client, first.ID, rule.ID).ExtractBandwidthLimitRule()
	require.NoError(t, err)
	rulePages, err := rules.ListBandwidthLimitRules(client, first.ID, rules.BandwidthLimitRulesListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	listedRules, err := rules.ExtractBandwidthLimitRules(rulePages)
	require.NoError(t, err)
	shown, err := policies.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	pages, err := policies.List(client, policies.ListOpts{Limit: 1, SortKey: "name", SortDir: "desc"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := policies.ExtractPolicies(pages)
	require.NoError(t, err)
	typePages, err := ruletypes.ListRuleTypes(client).AllPages(ctx)
	require.NoError(t, err)
	types, err := ruletypes.ExtractRuleTypes(typePages)
	require.NoError(t, err)
	detail, err := ruletypes.GetRuleType(ctx, client, "dscp_marking").Extract()
	require.NoError(t, err)
	require.NoError(t, rules.DeleteBandwidthLimitRule(ctx, client, first.ID, rule.ID).ExtractErr())
	require.NoError(t, policies.Delete(ctx, client, first.ID).ExtractErr())
	_, missing := policies.Get(ctx, client, first.ID).Extract()

	assert.True(t, second.IsDefault)
	assert.False(t, cleared.IsDefault)
	assert.Equal(t, "limited", updated.Description)
	assert.Equal(t, 3000, changed.MaxKBps)
	assert.Equal(t, 0, changed.MaxBurstKBps)
	assert.Equal(t, "ingress", changed.Direction)
	require.Len(t, detail.Drivers, 1)
	assert.Equal(t, "OVNQosDriver", detail.Drivers[0].Name)
	assert.Equal(t, changed, got)
	assert.Equal(t, []rules.BandwidthLimitRule{*changed}, listedRules)
	require.Len(t, shown.Rules, 1)
	assert.Equal(t, "bandwidth_limit", shown.Rules[0]["type"])
	assert.Equal(t, 3, shown.RevisionNumber)
	require.Len(t, listed, 2)
	assert.Equal(t, "b", listed[0].Name)
	assert.Equal(t, "a", listed[1].Name)
	assert.Equal(t, []ruletypes.RuleType{
		{Type: "bandwidth_limit"}, {Type: "dscp_marking"}, {Type: "minimum_bandwidth"},
	}, types)
	assert.True(t, gophercloud.ResponseCodeIs(missing, http.StatusNotFound), "%v", missing)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/qos/policies/requests.go
func TestGophercloudBindsQoSPolicies(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	policy, err := policies.Create(ctx, client, policies.CreateOpts{Name: "bound"}).Extract()
	require.NoError(t, err)

	var network struct {
		networks.Network
		policies.QoSPolicyExt
	}
	require.NoError(t, networks.Create(ctx, client, policies.NetworkCreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "n"}, QoSPolicyID: policy.ID,
	}).ExtractInto(&network))
	var port struct {
		ports.Port
		policies.QoSPolicyExt
	}
	require.NoError(t, ports.Create(ctx, client, policies.PortCreateOptsExt{
		CreateOptsBuilder: ports.CreateOpts{NetworkID: network.ID}, QoSPolicyID: policy.ID,
	}).ExtractInto(&port))
	bound := port.QoSPolicyID
	usedByPort := policies.Delete(ctx, client, policy.ID).ExtractErr()
	none := ""
	port.QoSPolicyID = ""
	require.NoError(t, ports.Update(ctx, client, port.ID, policies.PortUpdateOptsExt{
		UpdateOptsBuilder: ports.UpdateOpts{}, QoSPolicyID: &none,
	}).ExtractInto(&port))
	clearedPort := port.QoSPolicyID
	usedByNetwork := policies.Delete(ctx, client, policy.ID).ExtractErr()
	network.QoSPolicyID = ""
	require.NoError(t, networks.Update(ctx, client, network.ID, policies.NetworkUpdateOptsExt{
		UpdateOptsBuilder: networks.UpdateOpts{}, QoSPolicyID: &none,
	}).ExtractInto(&network))
	require.NoError(t, policies.Delete(ctx, client, policy.ID).ExtractErr())

	assert.Equal(t, policy.ID, bound)
	assert.True(t, gophercloud.ResponseCodeIs(usedByPort, http.StatusConflict), "%v", usedByPort)
	assert.True(t, gophercloud.ResponseCodeIs(usedByNetwork, http.StatusConflict), "%v", usedByNetwork)
	assert.Empty(t, clearedPort)
	assert.Empty(t, network.QoSPolicyID)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/layer3/routers/results.go
func TestGophercloudBindsQoSPoliciesToRouterGateways(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	policy, err := policies.Create(ctx, client, policies.CreateOpts{Name: "gateway"}).Extract()
	require.NoError(t, err)
	isExternal := true
	network, err := networks.Create(ctx, client, external.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "public"}, External: &isExternal,
	}).Extract()
	require.NoError(t, err)
	_, err = subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, IPVersion: gophercloud.IPv4, CIDR: "203.0.113.0/24",
	}).Extract()
	require.NoError(t, err)

	router, err := routers.Create(ctx, client, routers.CreateOpts{
		GatewayInfo: &routers.GatewayInfo{NetworkID: network.ID, QoSPolicyID: policy.ID},
	}).Extract()
	require.NoError(t, err)
	used := policies.Delete(ctx, client, policy.ID).ExtractErr()
	require.NoError(t, routers.Delete(ctx, client, router.ID).ExtractErr())
	require.NoError(t, policies.Delete(ctx, client, policy.ID).ExtractErr())

	assert.Equal(t, policy.ID, router.GatewayInfo.QoSPolicyID)
	assert.True(t, gophercloud.ResponseCodeIs(used, http.StatusConflict), "%v", used)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/qos/rules/requests.go
func TestGophercloudManagesQoSMarkingAndMinimumRules(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	policy, err := policies.Create(ctx, client, policies.CreateOpts{Name: "p"}).Extract()
	require.NoError(t, err)

	marking, err := rules.CreateDSCPMarkingRule(ctx, client, policy.ID,
		rules.CreateDSCPMarkingRuleOpts{DSCPMark: 26}).ExtractDSCPMarkingRule()
	require.NoError(t, err)
	mark := 0
	marked, err := rules.UpdateDSCPMarkingRule(ctx, client, policy.ID, marking.ID,
		rules.UpdateDSCPMarkingRuleOpts{DSCPMark: &mark}).ExtractDSCPMarkingRule()
	require.NoError(t, err)
	minimum, err := rules.CreateMinimumBandwidthRule(ctx, client, policy.ID,
		rules.CreateMinimumBandwidthRuleOpts{MinKBps: 100}).ExtractMinimumBandwidthRule()
	require.NoError(t, err)
	rate := 200
	raised, err := rules.UpdateMinimumBandwidthRule(ctx, client, policy.ID, minimum.ID,
		rules.UpdateMinimumBandwidthRuleOpts{MinKBps: &rate}).ExtractMinimumBandwidthRule()
	require.NoError(t, err)
	gotMarking, err := rules.GetDSCPMarkingRule(ctx, client, policy.ID, marking.ID).ExtractDSCPMarkingRule()
	require.NoError(t, err)
	pages, err := rules.ListMinimumBandwidthRules(client, policy.ID, rules.MinimumBandwidthRulesListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := rules.ExtractMinimumBandwidthRules(pages)
	require.NoError(t, err)
	gotMinimum, err := rules.GetMinimumBandwidthRule(ctx, client, policy.ID, minimum.ID).ExtractMinimumBandwidthRule()
	require.NoError(t, err)
	markingPages, err := rules.ListDSCPMarkingRules(client, policy.ID, rules.DSCPMarkingRulesListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	markings, err := rules.ExtractDSCPMarkingRules(markingPages)
	require.NoError(t, err)
	shownType, err := ruletypes.GetRuleType(ctx, client, "dscp_marking").Extract()
	require.NoError(t, err)
	shown, err := policies.Get(ctx, client, policy.ID).Extract()
	require.NoError(t, err)
	require.NoError(t, rules.DeleteDSCPMarkingRule(ctx, client, policy.ID, marking.ID).ExtractErr())
	require.NoError(t, rules.DeleteMinimumBandwidthRule(ctx, client, policy.ID, minimum.ID).ExtractErr())

	assert.Equal(t, 0, marked.DSCPMark)
	assert.Equal(t, marked, gotMarking)
	assert.Equal(t, []rules.DSCPMarkingRule{*marked}, markings)
	assert.Equal(t, raised, gotMinimum)
	assert.Equal(t, "egress", raised.Direction)
	assert.Equal(t, []rules.MinimumBandwidthRule{*raised}, listed)
	assert.Equal(t, "dscp_marking", shownType.Type)
	assert.Len(t, shown.Rules, 2)
}
