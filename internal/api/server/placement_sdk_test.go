package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/allocationcandidates"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/allocations"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/resourceclasses"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/resourceproviders"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/traits"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/usages"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func placementClient(t *testing.T, provider *gophercloud.ProviderClient, version string) *gophercloud.ServiceClient {
	t.Helper()
	client, err := openstack.NewPlacementV1(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	client.Microversion = version
	return client
}

func TestGophercloudManagesResourceProviders(t *testing.T) {
	client := placementClient(t, placementAdmin(t, startPlacementServer(t)), "1.39")
	ctx := t.Context()

	require.NoError(t, resourceclasses.Create(ctx, client, resourceclasses.CreateOpts{Name: "CUSTOM_GOLD"}).ExtractErr())
	require.NoError(t, traits.Create(ctx, client, "CUSTOM_FAST").ExtractErr())
	root, err := resourceproviders.Create(ctx, client, resourceproviders.CreateOpts{Name: "root"}).Extract()
	require.NoError(t, err)
	child, err := resourceproviders.Create(ctx, client, resourceproviders.CreateOpts{
		Name: "child", ParentProviderUUID: root.UUID,
	}).Extract()
	require.NoError(t, err)
	stocked, err := resourceproviders.UpdateInventories(ctx, client, child.UUID, resourceproviders.UpdateInventoriesOpts{
		Inventories: map[string]resourceproviders.Inventory{
			"CUSTOM_GOLD": {Total: 10, MinUnit: 1, MaxUnit: 10, StepSize: 1, AllocationRatio: 1.5},
		},
	}).Extract()
	require.NoError(t, err)
	marked, err := resourceproviders.UpdateTraits(ctx, client, child.UUID, resourceproviders.UpdateTraitsOpts{
		ResourceProviderGeneration: stocked.ResourceProviderGeneration, Traits: []string{"CUSTOM_FAST"},
	}).Extract()
	require.NoError(t, err)
	grouped, err := resourceproviders.UpdateAggregates(ctx, client, child.UUID, resourceproviders.UpdateAggregatesOpts{
		ResourceProviderGeneration: &marked.ResourceProviderGeneration, Aggregates: []string{placementOwner},
	}).Extract()
	require.NoError(t, err)
	pages, err := resourceproviders.List(client, resourceproviders.ListOpts{
		InTree: root.UUID, Required: "CUSTOM_FAST", MemberOf: placementOwner, Resources: "CUSTOM_GOLD:3",
	}).AllPages(ctx)
	require.NoError(t, err)
	found, err := resourceproviders.ExtractResourceProviders(pages)
	require.NoError(t, err)
	_, staleErr := resourceproviders.UpdateInventory(ctx, client, child.UUID, "CUSTOM_GOLD",
		resourceproviders.UpdateInventoryOpts{Inventory: resourceproviders.Inventory{
			Total: 1, MinUnit: 1, MaxUnit: 1, StepSize: 1, AllocationRatio: 1,
		}}).Extract()

	assert.Equal(t, root.UUID, child.RootProviderUUID)
	assert.InDelta(t, 1.5, stocked.Inventories["CUSTOM_GOLD"].AllocationRatio, 0)
	assert.Equal(t, []string{"CUSTOM_FAST"}, marked.Traits)
	assert.Equal(t, []string{placementOwner}, grouped.Aggregates)
	require.Len(t, found, 1)
	assert.Equal(t, child.UUID, found[0].UUID)
	assert.True(t, gophercloud.ResponseCodeIs(staleErr, http.StatusConflict), "%v", staleErr)

	require.NoError(t, resourceproviders.DeleteTraits(ctx, client, child.UUID).ExtractErr())
	require.NoError(t, traits.Delete(ctx, client, "CUSTOM_FAST").ExtractErr())
	require.NoError(t, resourceproviders.DeleteInventories(ctx, client, child.UUID).ExtractErr())
	require.NoError(t, resourceclasses.Delete(ctx, client, "CUSTOM_GOLD").ExtractErr())
	require.NoError(t, resourceproviders.Delete(ctx, client, child.UUID).ExtractErr())
}

func TestGophercloudClaimsAnAllocationCandidate(t *testing.T) {
	instance := startPlacementServer(t)
	admin := placementAdmin(t, instance)
	client := placementClient(t, admin, "1.38")
	ctx := t.Context()

	pages, err := allocationcandidates.List(client, allocationcandidates.ListOpts{
		Resources: "VCPU:2,MEMORY_MB:512", Required: []string{"COMPUTE_NODE"}, Limit: 5,
		ResourceGroups: map[string]allocationcandidates.ResourceGroup{"_DISK": {Resources: "DISK_GB:10"}},
	}).AllPages(ctx)
	require.NoError(t, err)
	candidates, err := allocationcandidates.ExtractAllocationCandidates(pages)
	require.NoError(t, err)
	require.Len(t, candidates.AllocationRequests, 1)
	chosen := candidates.AllocationRequests[0].Allocations[hypervisorUUID].Resources
	claim := allocations.UpdateOpts{
		Allocations:  map[string]allocations.ProviderAllocationsOpts{hypervisorUUID: {Resources: chosen}},
		ProjectID:    "claimed",
		UserID:       "user",
		ConsumerType: "COMPUTE_MIGRATION",
	}
	updateErr := allocations.Update(ctx, client, placementOwner, claim).ExtractErr()
	repeatErr := allocations.Update(ctx, client, placementOwner, claim).ExtractErr()
	held, err := allocations.Get(ctx, client, placementOwner).Extract()
	require.NoError(t, err)
	total, err := usages.Get(ctx, client, usages.GetOpts{ProjectID: "claimed"}).Extract()
	require.NoError(t, err)
	manageErr := allocations.Manage(ctx, client, allocations.ManageOpts{placementRoot: claim}).ExtractErr()

	require.NoError(t, updateErr)
	assert.Equal(t, map[string]int{"VCPU": 2, "MEMORY_MB": 512, "DISK_GB": 10}, chosen)
	assert.True(t, gophercloud.ResponseCodeIs(repeatErr, http.StatusConflict), "%v", repeatErr)
	assert.Equal(t, chosen, held.Allocations[hypervisorUUID].Resources)
	assert.Equal(t, usages.ConsumerTypeUsage{"VCPU": 2, "MEMORY_MB": 512, "DISK_GB": 10, "consumer_count": 1},
		total.Usages["COMPUTE_MIGRATION"])
	assert.NoError(t, manageErr)
	assert.NoError(t, allocations.Delete(ctx, client, placementOwner).ExtractErr())
}
