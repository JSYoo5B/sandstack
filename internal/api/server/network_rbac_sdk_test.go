package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rbacThirdProjectID = "0123456789abcdef0123456789abcdef"

type rbacClients struct {
	owner         *gophercloud.ServiceClient
	target        *gophercloud.ServiceClient
	ownerProject  string
	targetProject string
}

func newRBACClients(t *testing.T) rbacClients {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	owner, err := openstack.NewNetworkV2(primary, endpoint)
	require.NoError(t, err)
	target, err := openstack.NewNetworkV2(second, endpoint)
	require.NoError(t, err)
	return rbacClients{
		owner: owner, target: target,
		ownerProject: routerProjectID(t, primary), targetProject: routerProjectID(t, second),
	}
}

func listRBACPolicies(
	t *testing.T, client *gophercloud.ServiceClient, opts rbacpolicies.ListOpts,
) []rbacpolicies.RBACPolicy {
	t.Helper()
	pages, err := rbacpolicies.List(client, opts).AllPages(t.Context())
	require.NoError(t, err)
	policies, err := rbacpolicies.ExtractRBACPolicies(pages)
	require.NoError(t, err)
	return policies
}

func listNetworkIDs(t *testing.T, client *gophercloud.ServiceClient, opts networks.ListOpts) []string {
	t.Helper()
	pages, err := networks.List(client, opts).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	ids := make([]string, len(listed))
	for i, network := range listed {
		ids[i] = network.ID
	}
	return ids
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_mixin.py#L36-L72
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_common.py#L343-L357
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_v2.py#L253-L334
func TestGophercloudSharesNetworkWithSecondProject(t *testing.T) {
	clients := newRBACClients(t)
	ctx := t.Context()
	network, err := networks.Create(ctx, clients.owner, networks.CreateOpts{Name: "rbac-shared"}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(ctx, clients.owner, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "192.0.2.0/28", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	_, hiddenErr := networks.Get(ctx, clients.target, network.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(hiddenErr, http.StatusNotFound), "%v", hiddenErr)

	policy, err := rbacpolicies.Create(ctx, clients.owner, rbacpolicies.CreateOpts{
		Action:       rbacpolicies.ActionAccessShared,
		ObjectType:   "network",
		ObjectID:     network.ID,
		TargetTenant: clients.targetProject,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, rbacpolicies.ActionAccessShared, policy.Action)
	assert.Equal(t, "network", policy.ObjectType)
	assert.Equal(t, network.ID, policy.ObjectID)
	assert.Equal(t, clients.targetProject, policy.TargetTenant)
	assert.Equal(t, clients.ownerProject, policy.ProjectID)
	assert.Equal(t, clients.ownerProject, policy.TenantID)
	shown, err := rbacpolicies.Get(ctx, clients.owner, policy.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, policy, shown)
	assert.Equal(t, []rbacpolicies.RBACPolicy{*policy}, listRBACPolicies(t, clients.owner, rbacpolicies.ListOpts{
		ObjectType: "network", ObjectID: network.ID, TargetTenant: clients.targetProject,
		Action: rbacpolicies.ActionAccessShared, ProjectID: clients.ownerProject,
	}))
	assert.Empty(t, listRBACPolicies(t, clients.target, rbacpolicies.ListOpts{}))
	_, foreignErr := rbacpolicies.Get(ctx, clients.target, policy.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(foreignErr, http.StatusNotFound), "%v", foreignErr)
	targetView, err := networks.Get(ctx, clients.target, network.ID).Extract()
	require.NoError(t, err)
	assert.True(t, targetView.Shared)
	assert.Equal(t, clients.ownerProject, targetView.ProjectID)
	assert.Equal(t, []string{subnet.ID}, targetView.Subnets)
	ownerView, err := networks.Get(ctx, clients.owner, network.ID).Extract()
	require.NoError(t, err)
	assert.False(t, ownerView.Shared)
	shared := true
	assert.Equal(t, []string{network.ID}, listNetworkIDs(t, clients.target, networks.ListOpts{Shared: &shared}))
	assert.Contains(t, listNetworkIDs(t, clients.target, networks.ListOpts{}), network.ID)
	assert.Empty(t, listNetworkIDs(t, clients.owner, networks.ListOpts{Shared: &shared}))
}

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_mixin.py#L74-L118
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_v2.py#L292-L334
func TestGophercloudRBACPolicyProtectsTargetPorts(t *testing.T) {
	clients := newRBACClients(t)
	ctx := t.Context()
	network, err := networks.Create(ctx, clients.owner, networks.CreateOpts{Name: "rbac-ports"}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(ctx, clients.owner, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "198.51.100.0/28", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	policy, err := rbacpolicies.Create(ctx, clients.owner, rbacpolicies.CreateOpts{
		Action: rbacpolicies.ActionAccessShared, ObjectType: "network",
		ObjectID: network.ID, TargetTenant: clients.targetProject,
	}).Extract()
	require.NoError(t, err)

	port, err := ports.Create(ctx, clients.target, ports.CreateOpts{NetworkID: network.ID, Name: "guest"}).Extract()
	require.NoError(t, err)

	assert.Equal(t, clients.targetProject, port.ProjectID)
	require.Len(t, port.FixedIPs, 1)
	assert.Equal(t, subnet.ID, port.FixedIPs[0].SubnetID)
	deleteErr := rbacpolicies.Delete(ctx, clients.owner, policy.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(deleteErr, http.StatusConflict), "%v", deleteErr)
	_, moveErr := rbacpolicies.Update(ctx, clients.owner, policy.ID, rbacpolicies.UpdateOpts{
		TargetTenant: rbacThirdProjectID,
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(moveErr, http.StatusConflict), "%v", moveErr)
	networkDeleteErr := networks.Delete(ctx, clients.owner, network.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(networkDeleteErr, http.StatusConflict), "%v", networkDeleteErr)
	_, err = networks.Get(ctx, clients.target, network.ID).Extract()
	assert.NoError(t, err)

	require.NoError(t, ports.Delete(ctx, clients.target, port.ID).ExtractErr())

	moved, err := rbacpolicies.Update(ctx, clients.owner, policy.ID, rbacpolicies.UpdateOpts{
		TargetTenant: rbacThirdProjectID,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, rbacThirdProjectID, moved.TargetTenant)
	_, hiddenErr := networks.Get(ctx, clients.target, network.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(hiddenErr, http.StatusNotFound), "%v", hiddenErr)
	_, portErr := ports.Create(ctx, clients.target, ports.CreateOpts{NetworkID: network.ID}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(portErr, http.StatusNotFound), "%v", portErr)
	require.NoError(t, rbacpolicies.Delete(ctx, clients.owner, policy.ID).ExtractErr())
	_, goneErr := rbacpolicies.Get(ctx, clients.owner, policy.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(goneErr, http.StatusNotFound), "%v", goneErr)
}
