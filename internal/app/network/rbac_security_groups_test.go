package network_test

import (
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func groupShareRequest(groupID, target string) app.RBACPolicyCreate {
	return app.RBACPolicyCreate{
		ObjectType: domain.RBACObjectSecurityGroup, ObjectID: groupID,
		TargetProject: target, Action: domain.RBACActionAccessShared,
	}
}

func TestSecurityGroupRBACSharedReadsAttachmentAndOwnerOnlyMutation(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	service.WithClock(func() time.Time { return now })
	group, err := service.CreateSecurityGroup("owner", "same-name", "shared", true)
	require.NoError(t, err)
	require.NoError(t, service.AddResourceTag("owner", app.TagSecurityGroup, group.ID, "shared-tag"))
	group, err = service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	targetNetwork, err := service.Create("target", "target-owned", false)
	require.NoError(t, err)
	localGroup, err := service.CreateSecurityGroup("target", "same-name", "local", true)
	require.NoError(t, err)
	ownerQuota, targetQuota := service.QuotaDetails("owner"), service.QuotaDetails("target")
	now = now.Add(time.Minute)
	policy, err := service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "target"))
	require.NoError(t, err)

	shared, err := service.GetSecurityGroup("target", group.ID)
	require.NoError(t, err)
	assert.Equal(t, group, shared, "sharing does not revise or copy the group or its nested rules")
	assert.True(t, service.SecurityGroupShared("target", group.ID))
	assert.False(t, service.SecurityGroupShared("owner", group.ID))
	_, err = service.Get("target", fixtureID(1000))
	assert.ErrorIs(t, err, app.ErrNetworkNotFound, "group sharing grants no network visibility")
	listed, err := service.ListSecurityGroups("target", app.SecurityGroupFilter{SharedStates: []bool{true}})
	require.NoError(t, err)
	assert.Equal(t, []domain.SecurityGroup{group}, listed)
	names, err := service.ListSecurityGroups("target", app.SecurityGroupFilter{Names: []string{group.Name}})
	require.NoError(t, err)
	assert.Len(t, names, 2)
	owned, err := service.ListSecurityGroups("target", app.SecurityGroupFilter{ProjectIDs: []string{"target"}})
	require.NoError(t, err)
	assert.Contains(t, owned, localGroup)
	assert.NotContains(t, owned, group, "Nova's existing owner-only selection seam stays bounded")
	tags, err := service.ResourceTags("target", app.TagSecurityGroup, group.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"shared-tag"}, tags)
	assert.ErrorIs(t, service.AddResourceTag("target", app.TagSecurityGroup, group.ID, "forbidden"), app.ErrTagResourceForbidden)
	name := "forbidden"
	_, err = service.UpdateSecurityGroup("target", group.ID, app.SecurityGroupUpdate{Name: &name})
	assert.ErrorIs(t, err, app.ErrSecurityGroupForbidden)
	assert.ErrorIs(t, service.DeleteSecurityGroup("target", group.ID), app.ErrSecurityGroupForbidden)
	_, err = service.CreateSecurityGroupRule("target", group.ID, quotaSecurityGroupRule(22))
	assert.ErrorIs(t, err, app.ErrSecurityGroupRuleForbidden)
	_, err = service.GetSecurityGroupRule("target", group.Rules[0].ID)
	assert.ErrorIs(t, err, app.ErrSecurityGroupRuleForbidden)
	assert.ErrorIs(t, service.DeleteSecurityGroupRule("target", group.Rules[0].ID), app.ErrSecurityGroupRuleForbidden)
	rules, err := service.ListSecurityGroupRules("target", app.SecurityGroupRuleFilter{GroupIDs: []string{group.ID}})
	require.NoError(t, err)
	assert.Empty(t, rules)
	_, err = service.CreateSecurityGroupRule("target", localGroup.ID, domain.SecurityGroupRule{
		Direction: "ingress", EtherType: "IPv4", RemoteGroupID: group.ID,
	})
	require.NoError(t, err, "a visible shared group may be a remote-group reference")

	selected := []string{group.ID}
	port, err := service.CreatePortWithOptions("target", targetNetwork.ID, "shared-policy", false, nil, nil, &selected)
	require.NoError(t, err)
	assert.Equal(t, selected, port.SecurityGroups)
	assert.Equal(t, ownerQuota.Used.SecurityGroup, service.QuotaDetails("owner").Used.SecurityGroup)
	assert.Equal(t, ownerQuota.Used.SecurityGroupRule, service.QuotaDetails("owner").Used.SecurityGroupRule)
	assert.Equal(t, targetQuota.Used.SecurityGroup, service.QuotaDetails("target").Used.SecurityGroup)
	assert.Equal(t, ownerQuota.Used.RBACPolicy+1, service.QuotaDetails("owner").Used.RBACPolicy)
	assert.ErrorIs(t, service.DeleteRBACPolicy("owner", policy.ID), app.ErrRBACPolicyInUse)
	_, err = service.UpdateRBACPolicyTarget("owner", policy.ID, "third")
	assert.ErrorIs(t, err, app.ErrRBACPolicyInUse)
	unchanged, err := service.UpdateRBACPolicyTarget("owner", policy.ID, "target")
	require.NoError(t, err)
	assert.Equal(t, policy, unchanged)

	_, err = service.UpdatePort("target", port.ID, app.PortUpdate{SecurityGroups: &[]string{}})
	require.NoError(t, err)
	require.NoError(t, service.DeleteRBACPolicy("owner", policy.ID))
	_, err = service.GetSecurityGroup("target", group.ID)
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
	_, err = service.ResourceTags("target", app.TagSecurityGroup, group.ID)
	assert.ErrorIs(t, err, app.ErrTagResourceForbidden)
	_, err = service.CreatePortWithOptions("target", targetNetwork.ID, "revoked", false, nil, nil, &selected)
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
	current, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Equal(t, group, current)
}

func TestSecurityGroupRBACPolicyErrorsQuotaAndCascade(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	group, err := service.CreateSecurityGroup("owner", "custom", "", true)
	require.NoError(t, err)
	for _, request := range []app.RBACPolicyCreate{
		groupShareRequest("missing", "target"), groupShareRequest(group.ID, "target"),
	} {
		caller := "other"
		_, err = service.CreateRBACPolicy(caller, request)
		require.ErrorIs(t, err, app.ErrRBACSecurityGroupInvalid)
		var invalid *app.RBACSecurityGroupInvalidError
		require.ErrorAs(t, err, &invalid)
		assert.Equal(t, request.ObjectID == "missing", invalid.Missing)
	}
	limit := 1
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	beforeGroup, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	policy, err := service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "target"))
	require.NoError(t, err)
	beforeIDs := *generated
	_, err = service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "third"))
	assert.ErrorIs(t, err, app.ErrRBACPolicyOverQuota)
	assert.Equal(t, beforeIDs, *generated)
	_, err = service.UpdateRBACPolicyTarget("owner", policy.ID, "third")
	require.NoError(t, err)
	current, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Equal(t, beforeGroup, current)
	require.NoError(t, service.DeleteSecurityGroup("owner", group.ID))
	assert.Zero(t, service.QuotaDetails("owner").Used.RBACPolicy)
	_, err = service.GetRBACPolicy("owner", policy.ID)
	assert.ErrorIs(t, err, app.ErrRBACPolicyNotFound)
}

func TestSecurityGroupRBACDefaultSharingAndCrossObjectIDIsolation(t *testing.T) {
	initial, _ := newNetworkQuotaFixture()
	defaults, err := initial.ListSecurityGroups("owner", app.SecurityGroupFilter{Names: []string{"default"}})
	require.NoError(t, err)
	require.Len(t, defaults, 1)
	collision := defaults[0].ID
	counter := 0
	service := app.New(domain.Network{ID: collision, ProjectID: "owner"}, func() string {
		counter++
		return fixtureID(10000 + counter)
	})
	beforeNetwork, err := service.Get("owner", collision)
	require.NoError(t, err)
	beforeGroup, err := service.GetSecurityGroup("owner", collision)
	require.NoError(t, err)
	groupPolicy, err := service.CreateRBACPolicy("owner", groupShareRequest(collision, "target"))
	require.NoError(t, err, "default groups may be shared")
	assert.False(t, service.NetworkShared("target", collision))
	_, err = service.Get("target", collision)
	assert.ErrorIs(t, err, app.ErrNetworkNotFound)
	afterNetwork, err := service.Get("owner", collision)
	require.NoError(t, err)
	assert.Equal(t, beforeNetwork, afterNetwork)
	_, err = service.CreateRBACPolicy("owner", shareRequest(collision, "target"))
	require.NoError(t, err, "duplicate tuples are scoped by object type")
	assert.True(t, service.NetworkShared("target", collision))
	require.NoError(t, service.Delete("owner", collision))
	_, err = service.GetRBACPolicy("owner", groupPolicy.ID)
	require.NoError(t, err, "network cascade must retain a same-ID group policy")
	shared, err := service.GetSecurityGroup("target", collision)
	require.NoError(t, err)
	assert.Equal(t, beforeGroup, shared)
	require.NoError(t, service.DeleteRBACPolicy("owner", groupPolicy.ID))
	assert.ErrorIs(t, service.DeleteSecurityGroup("owner", collision), app.ErrSecurityGroupDefaultDelete)
}

// Generic RBAC callbacks exempt concrete owner targets, but wildcard removal
// requires explicit policies for every bound project, including the owner.
func TestSecurityGroupRBACInternalWildcardCoverageAndOwnerTargetExemption(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	group, err := service.CreateSecurityGroup("owner", "shared", "", true)
	require.NoError(t, err)
	targetNetwork, err := service.Create("target", "target-owned", false)
	require.NoError(t, err)
	concrete, err := service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "target"))
	require.NoError(t, err)
	selected := []string{group.ID}
	_, err = service.CreatePortWithOptions("target", targetNetwork.ID, "unbound", false, nil, nil, &selected)
	require.NoError(t, err)
	wildcard, err := service.UpdateRBACPolicyTarget("owner", concrete.ID, "*")
	require.NoError(t, err, "broadening access to wildcard bypasses the old-target dependency check")
	concrete, err = service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "target"))
	require.NoError(t, err)
	require.NoError(t, service.DeleteRBACPolicy("owner", concrete.ID), "wildcard still covers the target port")
	err = service.DeleteRBACPolicy("owner", wildcard.ID)
	require.ErrorIs(t, err, app.ErrRBACPolicyInUse)
	var inUse *app.RBACPolicyInUseError
	require.ErrorAs(t, err, &inUse)
	assert.Equal(t, "*", inUse.TargetProject)
	_, err = service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "target"))
	require.NoError(t, err)
	_, err = service.CreatePortWithOptions("owner", fixtureID(1000), "owner-port", false, nil, nil, &selected)
	require.NoError(t, err)
	assert.ErrorIs(t, service.DeleteRBACPolicy("owner", wildcard.ID), app.ErrRBACPolicyInUse,
		"the owner port also requires an explicit policy when removing wildcard")
	ownerPolicy, err := service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "owner"))
	require.NoError(t, err)
	assert.True(t, service.SecurityGroupShared("owner", group.ID))
	require.NoError(t, service.DeleteRBACPolicy("owner", wildcard.ID))
	require.NoError(t, service.DeleteRBACPolicy("owner", ownerPolicy.ID),
		"a concrete owner-target policy is exempt even when owner ports reference the group")
	assert.False(t, service.SecurityGroupShared("owner", group.ID))
}

func TestSecurityGroupRBACSharedStatefulValidationAndActionSnapshots(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	stateful, err := service.CreateSecurityGroup("owner", "stateful", "", true)
	require.NoError(t, err)
	stateless, err := service.CreateSecurityGroup("owner", "stateless", "", false)
	require.NoError(t, err)
	for _, group := range []domain.SecurityGroup{stateful, stateless} {
		_, err = service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "target"))
		require.NoError(t, err)
	}
	targetNetwork, err := service.Create("target", "target-owned", false)
	require.NoError(t, err)
	groups := []string{stateful.ID, stateless.ID, "missing"}
	_, err = service.CreatePortWithOptions("target", targetNetwork.ID, "invalid", false, nil, nil, &groups)
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound, "visibility validation precedes stateful mixing")
	groups = groups[:2]
	_, err = service.CreatePortWithOptions("target", targetNetwork.ID, "mixed", false, nil, nil, &groups)
	assert.ErrorIs(t, err, app.ErrSecurityGroupConflict)
	assert.Zero(t, service.QuotaDetails("target").Used.Port)
	actions := app.RBACActions(domain.RBACObjectSecurityGroup)
	assert.Equal(t, []string{domain.RBACActionAccessShared}, actions)
	actions[0] = "mutated"
	assert.Equal(t, []string{domain.RBACActionAccessShared}, app.RBACActions(domain.RBACObjectSecurityGroup))
	assert.Equal(t, app.NetworkRBACActions(), app.RBACActions(domain.RBACObjectNetwork))
}

func TestSecurityGroupRBACSharedUpdatePolicyPrecedesReservedNameValidation(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	group, err := service.CreateSecurityGroup("owner", "shared", "", true)
	require.NoError(t, err)
	_, err = service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "target"))
	require.NoError(t, err)
	reserved := "default"

	_, err = service.UpdateSecurityGroup("target", group.ID, app.SecurityGroupUpdate{Name: &reserved})
	assert.ErrorIs(t, err, app.ErrSecurityGroupForbidden)
	current, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Equal(t, group, current)
	_, err = service.UpdateSecurityGroup("owner", group.ID, app.SecurityGroupUpdate{Name: &reserved})
	assert.ErrorIs(t, err, app.ErrSecurityGroupDefaultName)
	_, err = service.UpdateSecurityGroup("owner", "missing", app.SecurityGroupUpdate{Name: &reserved})
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
}
