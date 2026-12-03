package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	rbacTargetProject = "target"
	rbacThirdProject  = "third"
)

func shareRequest(networkID, target string) app.RBACPolicyCreate {
	return app.RBACPolicyCreate{
		ObjectType:    domain.RBACObjectNetwork,
		ObjectID:      networkID,
		TargetProject: target,
		Action:        domain.RBACActionAccessShared,
	}
}

func newSharedNetworkFixture(t *testing.T) (*app.Service, domain.Network, domain.Subnet) {
	t.Helper()
	seed, service := newPortFixture()
	subnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.0.0.0/28"), EnableDHCP: true,
	})
	require.NoError(t, err)
	return service, seed, subnet
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_common.py#L343-L357
// https://github.com/openstack/neutron-lib/blob/230215ce9823bcc4fec68adaf4863fed831d6bb4/neutron_lib/db/model_query.py#L153-L168
func TestRBACPolicySharesNetworkWithTargetProject(t *testing.T) {
	service, seed, subnet := newSharedNetworkFixture(t)
	require.Empty(t, service.List(rbacTargetProject, app.ListFilter{}))

	policy, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacTargetProject))
	require.NoError(t, err)

	assert.Equal(t, domain.RBACPolicy{
		ID:            policy.ID,
		ProjectID:     seed.ProjectID,
		ObjectType:    domain.RBACObjectNetwork,
		ObjectID:      seed.ID,
		TargetProject: rbacTargetProject,
		Action:        domain.RBACActionAccessShared,
	}, policy)
	assert.Equal(t, []string{seed.ID}, networkIDs(service.List(rbacTargetProject, app.ListFilter{})))
	assert.Empty(t, service.List(rbacThirdProject, app.ListFilter{}))
	assert.True(t, service.NetworkShared(rbacTargetProject, seed.ID))
	assert.False(t, service.NetworkShared(seed.ProjectID, seed.ID))
	assert.False(t, service.NetworkShared(rbacThirdProject, seed.ID))
	shared, unshared := true, false
	assert.Len(t, service.List(rbacTargetProject, app.ListFilter{Shared: &shared}), 1)
	assert.Empty(t, service.List(rbacTargetProject, app.ListFilter{Shared: &unshared}))
	assert.Empty(t, service.List(seed.ProjectID, app.ListFilter{Shared: &shared}))
	visibleSubnet, err := service.GetSubnet(rbacTargetProject, subnet.ID)
	require.NoError(t, err)
	assert.Equal(t, subnet.ID, visibleSubnet.ID)
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_v2.py#L253-L290
func TestRBACPolicyCreationRequiresOwnedNetworkAndValidAction(t *testing.T) {
	service, seed, _ := newSharedNetworkFixture(t)
	_, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacTargetProject))
	require.NoError(t, err)

	_, unknownErr := service.CreateRBACPolicy(seed.ProjectID, shareRequest(fixtureID(99), rbacTargetProject))
	_, hiddenErr := service.CreateRBACPolicy(rbacThirdProject, shareRequest(seed.ID, rbacTargetProject))
	_, notOwnedErr := service.CreateRBACPolicy(rbacTargetProject, shareRequest(seed.ID, rbacThirdProject))
	invalid := shareRequest(seed.ID, rbacThirdProject)
	invalid.Action = "access_as_readonly"
	_, actionErr := service.CreateRBACPolicy(seed.ProjectID, invalid)
	_, duplicateErr := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacTargetProject))
	otherType := shareRequest(seed.ID, rbacThirdProject)
	otherType.ObjectType = "security_group"
	_, typeErr := service.CreateRBACPolicy(seed.ProjectID, otherType)

	assert.ErrorIs(t, unknownErr, app.ErrNetworkNotFound)
	assert.ErrorIs(t, hiddenErr, app.ErrNetworkNotFound)
	assert.ErrorIs(t, notOwnedErr, app.ErrRBACNetworkNotOwned)
	assert.ErrorIs(t, actionErr, app.ErrRBACInvalidAction)
	assert.ErrorIs(t, duplicateErr, app.ErrRBACPolicyDuplicate)
	assert.ErrorIs(t, typeErr, app.ErrRBACObjectTypeUnknown)
	assert.Len(t, service.ListRBACPolicies(seed.ProjectID, app.RBACPolicyFilter{}), 1)
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_v2.py#L292-L334
func TestRBACPolicyDeletionKeepsTargetPortsReachable(t *testing.T) {
	service, seed, _ := newSharedNetworkFixture(t)
	policy, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacTargetProject))
	require.NoError(t, err)
	port, err := service.CreatePort(rbacTargetProject, seed.ID, "guest", false, nil)
	require.NoError(t, err)
	require.Equal(t, rbacTargetProject, port.ProjectID)

	deleteErr := service.DeleteRBACPolicy(seed.ProjectID, policy.ID)
	_, updateErr := service.UpdateRBACPolicyTarget(seed.ProjectID, policy.ID, rbacThirdProject)

	assert.ErrorIs(t, deleteErr, app.ErrRBACPolicyInUse)
	assert.ErrorIs(t, updateErr, app.ErrRBACPolicyInUse)
	assert.ErrorIs(t, service.Delete(seed.ProjectID, seed.ID), app.ErrNetworkInUse)
	kept, err := service.GetRBACPolicy(seed.ProjectID, policy.ID)
	require.NoError(t, err)
	assert.Equal(t, rbacTargetProject, kept.TargetProject)

	require.NoError(t, service.DeletePort(rbacTargetProject, port.ID))

	require.NoError(t, service.DeleteRBACPolicy(seed.ProjectID, policy.ID))
	assert.Empty(t, service.List(rbacTargetProject, app.ListFilter{}))
	_, err = service.CreatePort(rbacTargetProject, seed.ID, "late", false, nil)
	assert.ErrorIs(t, err, app.ErrNetworkNotFound)
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_v2.py#L301-L334
func TestWildcardRBACPolicyCoversPortsWithoutOtherPolicies(t *testing.T) {
	service, seed, _ := newSharedNetworkFixture(t)
	wildcard, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, domain.RBACTargetAllProjects))
	require.NoError(t, err)
	targeted, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacTargetProject))
	require.NoError(t, err)
	_, err = service.CreatePort(rbacTargetProject, seed.ID, "targeted", false, nil)
	require.NoError(t, err)
	third, err := service.CreatePort(rbacThirdProject, seed.ID, "wildcard", false, nil)
	require.NoError(t, err)
	require.True(t, service.NetworkShared(seed.ProjectID, seed.ID))

	wildcardErr := service.DeleteRBACPolicy(seed.ProjectID, wildcard.ID)
	targetedErr := service.DeleteRBACPolicy(seed.ProjectID, targeted.ID)

	assert.ErrorIs(t, wildcardErr, app.ErrRBACPolicyInUse)
	assert.NoError(t, targetedErr)

	require.NoError(t, service.DeletePort(rbacThirdProject, third.ID))
	_, err = service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacTargetProject))
	require.NoError(t, err)

	assert.NoError(t, service.DeleteRBACPolicy(seed.ProjectID, wildcard.ID))
	assert.False(t, service.NetworkShared(seed.ProjectID, seed.ID))
	assert.True(t, service.NetworkShared(rbacTargetProject, seed.ID))
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_mixin.py#L74-L96
func TestRBACPolicyUpdateMovesSharedAccess(t *testing.T) {
	service, seed, _ := newSharedNetworkFixture(t)
	policy, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacTargetProject))
	require.NoError(t, err)
	other, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, seed.ProjectID))
	require.NoError(t, err)

	unchanged, unchangedErr := service.UpdateRBACPolicyTarget(seed.ProjectID, policy.ID, rbacTargetProject)
	_, duplicateErr := service.UpdateRBACPolicyTarget(seed.ProjectID, policy.ID, seed.ProjectID)
	_, foreignErr := service.UpdateRBACPolicyTarget(rbacTargetProject, policy.ID, rbacThirdProject)
	moved, movedErr := service.UpdateRBACPolicyTarget(seed.ProjectID, policy.ID, rbacThirdProject)

	require.NoError(t, unchangedErr)
	assert.Equal(t, policy, unchanged)
	assert.ErrorIs(t, duplicateErr, app.ErrRBACPolicyDuplicate)
	assert.ErrorIs(t, foreignErr, app.ErrRBACPolicyNotFound)
	require.NoError(t, movedErr)
	assert.Equal(t, rbacThirdProject, moved.TargetProject)
	assert.Empty(t, service.List(rbacTargetProject, app.ListFilter{}))
	assert.Len(t, service.List(rbacThirdProject, app.ListFilter{}), 1)
	assert.NoError(t, service.DeleteRBACPolicy(seed.ProjectID, other.ID))
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_mixin.py#L133-L153
func TestRBACPolicyListIsScopedToCreatorAndFiltered(t *testing.T) {
	service, seed, _ := newSharedNetworkFixture(t)
	first, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacTargetProject))
	require.NoError(t, err)
	second, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacThirdProject))
	require.NoError(t, err)

	all := service.ListRBACPolicies(seed.ProjectID, app.RBACPolicyFilter{})
	targeted := service.ListRBACPolicies(seed.ProjectID, app.RBACPolicyFilter{
		TargetProjects: []string{rbacThirdProject}, ObjectIDs: []string{seed.ID},
	})
	conflicting := service.ListRBACPolicies(seed.ProjectID, app.RBACPolicyFilter{
		ProjectIDs: []string{seed.ProjectID}, TenantIDs: []string{rbacTargetProject},
	})
	foreign := service.ListRBACPolicies(rbacTargetProject, app.RBACPolicyFilter{})
	_, foreignGetErr := service.GetRBACPolicy(rbacTargetProject, first.ID)

	assert.Equal(t, []domain.RBACPolicy{first, second}, all)
	assert.Equal(t, []domain.RBACPolicy{second}, targeted)
	assert.Empty(t, conflicting)
	assert.Empty(t, foreign)
	assert.ErrorIs(t, foreignGetErr, app.ErrRBACPolicyNotFound)
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_models.py#L86-L99
func TestRBACPoliciesFollowNetworkDeletionAndReset(t *testing.T) {
	service, seed, _ := newSharedNetworkFixture(t)
	network, err := service.Create(seed.ProjectID, "extra", false)
	require.NoError(t, err)
	_, err = service.CreateRBACPolicy(seed.ProjectID, shareRequest(network.ID, rbacTargetProject))
	require.NoError(t, err)
	kept, err := service.CreateRBACPolicy(seed.ProjectID, shareRequest(seed.ID, rbacTargetProject))
	require.NoError(t, err)

	require.NoError(t, service.Delete(seed.ProjectID, network.ID))

	assert.Equal(t, []domain.RBACPolicy{kept}, service.ListRBACPolicies(seed.ProjectID, app.RBACPolicyFilter{}))
	assert.Equal(t, 1, service.QuotaDetails(seed.ProjectID).Used.RBACPolicy)

	service.Reset()

	assert.Empty(t, service.ListRBACPolicies(seed.ProjectID, app.RBACPolicyFilter{}))
	assert.Empty(t, service.List(rbacTargetProject, app.ListFilter{}))
}
