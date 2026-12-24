package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/agents"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/policies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkAdminQoS(t *testing.T, env *Env) {
	primary := env.Primary()
	member := primary.Network()
	admin := env.Admin().Network()
	env.RequireNetworkExtension(member, "qos")
	ctx := env.Ctx()

	_, err := policies.Create(ctx, member, policies.CreateOpts{Name: env.Name("policy")}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	policy, err := policies.Create(ctx, admin, policies.CreateOpts{
		Name: env.Name("policy"), Description: "conformance policy",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("QoS policy "+policy.ID, func(ctx context.Context) error {
		return policies.Delete(ctx, admin, policy.ID).ExtractErr()
	})

	assert.Empty(t, policy.Rules)

	limit, err := rules.CreateBandwidthLimitRule(ctx, admin, policy.ID, rules.CreateBandwidthLimitRuleOpts{
		MaxKBps: 2000, MaxBurstKBps: 200,
	}).ExtractBandwidthLimitRule()
	require.NoError(t, err)

	assert.Equal(t, "egress", limit.Direction)

	_, err = rules.CreateBandwidthLimitRule(ctx, admin, policy.ID, rules.CreateBandwidthLimitRuleOpts{
		MaxKBps: 3000,
	}).ExtractBandwidthLimitRule()

	assertStatusCode(t, err, http.StatusConflict)

	marking, err := rules.CreateDSCPMarkingRule(ctx, admin, policy.ID, rules.CreateDSCPMarkingRuleOpts{
		DSCPMark: 26,
	}).ExtractDSCPMarkingRule()
	require.NoError(t, err)

	faster := 4000
	updated, err := rules.UpdateBandwidthLimitRule(ctx, admin, policy.ID, limit.ID, rules.UpdateBandwidthLimitRuleOpts{
		MaxKBps: &faster,
	}).ExtractBandwidthLimitRule()
	require.NoError(t, err)

	assert.Equal(t, faster, updated.MaxKBps)
	assertStatusCode(t, policies.Get(ctx, member, policy.ID).Err, http.StatusNotFound)

	grant, err := rbacpolicies.Create(ctx, admin, rbacpolicies.CreateOpts{
		Action: rbacpolicies.ActionAccessShared, ObjectType: "qos_policy",
		ObjectID: policy.ID, TargetTenant: primary.ProjectID(),
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("RBAC policy "+grant.ID, func(ctx context.Context) error {
		return rbacpolicies.Delete(ctx, admin, grant.ID).ExtractErr()
	})
	shared, err := policies.Get(ctx, member, policy.ID).Extract()
	require.NoError(t, err)

	assert.Len(t, shared.Rules, 2)

	network, _ := createNetworkWithSubnet(t, env, member)
	port := createPortFrom(t, env, member, policies.PortCreateOptsExt{
		CreateOptsBuilder: ports.CreateOpts{Name: env.Name("port"), NetworkID: network.ID},
		QoSPolicyID:       policy.ID,
	})
	var bound struct {
		ports.Port
		policies.QoSPolicyExt
	}
	require.NoError(t, ports.Get(ctx, member, port.ID).ExtractInto(&bound))

	assert.Equal(t, policy.ID, bound.QoSPolicyID)
	assertStatusCode(t, policies.Delete(ctx, admin, policy.ID).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, rbacpolicies.Delete(ctx, admin, grant.ID).ExtractErr(), http.StatusConflict)

	none := ""
	require.NoError(t, ports.Update(ctx, member, port.ID, policies.PortUpdateOptsExt{
		UpdateOptsBuilder: ports.UpdateOpts{}, QoSPolicyID: &none,
	}).Err)
	require.NoError(t, rules.DeleteDSCPMarkingRule(ctx, admin, policy.ID, marking.ID).ExtractErr())
	require.NoError(t, policies.Delete(ctx, admin, policy.ID).ExtractErr())

	assertStatusCode(t, policies.Get(ctx, admin, policy.ID).Err, http.StatusNotFound)
}

// The agents of a cloud are its own configuration, so their list is not recorded.
func networkAdminAgents(t *testing.T, env *Env) {
	admin := env.Admin().Network()
	member := env.Primary().Network()
	ctx := env.Ctx()
	var listed []agents.Agent
	env.Quietly(func() {
		pages, err := agents.List(admin, agents.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		listed, err = agents.ExtractAgents(pages)
		require.NoError(t, err)
	})

	require.NotEmpty(t, listed)
	for _, agent := range listed {
		assert.NotEmpty(t, agent.Host)
		assert.NotEmpty(t, agent.AgentType)
	}

	pages, err := agents.List(member, agents.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	visible, err := agents.ExtractAgents(pages)
	require.NoError(t, err)

	assert.Empty(t, visible)

	env.Alias(listed[0].ID, "agent")

	assertStatusCode(t, agents.Get(ctx, member, listed[0].ID).Err, http.StatusNotFound)
	assertStatusCode(t, agents.Get(ctx, admin, missingComputeID).Err, http.StatusNotFound)
}
