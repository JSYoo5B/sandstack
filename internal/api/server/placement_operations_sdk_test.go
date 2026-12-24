package server_test

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/allocations"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/resourceclasses"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/resourceproviders"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/traits"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudReadsPlacementNames(t *testing.T) {
	client := placementClient(t, placementAdmin(t, startPlacementServer(t)), "1.39")

	t.Run("resource classes", func(t *testing.T) {
		require.NoError(t, resourceclasses.Update(t.Context(), client, "CUSTOM_GOLD").ExtractErr())
		require.NoError(t, resourceclasses.Update(t.Context(), client, "CUSTOM_GOLD").ExtractErr())

		class, err := resourceclasses.Get(t.Context(), client, "CUSTOM_GOLD").Extract()
		require.NoError(t, err)
		listed := listedNames(t, resourceclasses.List(client), resourceclasses.ExtractResourceClasses,
			func(c resourceclasses.ResourceClass) string { return c.Name })

		assert.Equal(t, "CUSTOM_GOLD", class.Name)
		require.Len(t, class.Links, 1)
		assert.Equal(t, resourceclasses.Link{Rel: "self", Href: "/placement/resource_classes/CUSTOM_GOLD"}, class.Links[0])
		assert.Subset(t, listed, []string{"VCPU", "MEMORY_MB", "CUSTOM_GOLD"})
		requireNotFound(t, resourceclasses.Get(t.Context(), client, "CUSTOM_NONE").Err)
	})

	t.Run("traits", func(t *testing.T) {
		require.NoError(t, traits.Create(t.Context(), client, "CUSTOM_FAST").ExtractErr())
		names := func(opts traits.ListOpts) []string {
			return listedNames(t, traits.List(client, opts), traits.ExtractTraits,
				func(name string) string { return name })
		}
		unused := false

		require.NoError(t, traits.Get(t.Context(), client, "CUSTOM_FAST").ExtractErr())
		requireNotFound(t, traits.Get(t.Context(), client, "CUSTOM_NONE").Err)
		assert.Equal(t, []string{"CUSTOM_FAST"}, names(traits.ListOpts{Name: "startswith:CUSTOM_"}))
		assert.Equal(t, []string{"CUSTOM_FAST"}, names(traits.ListOpts{Name: "in:CUSTOM_FAST,CUSTOM_NONE", Associated: &unused}))
		assert.Contains(t, names(traits.ListOpts{}), "COMPUTE_NODE")
	})
}

func TestGophercloudReadsAResourceProvider(t *testing.T) {
	client := placementClient(t, placementAdmin(t, startPlacementServer(t)), "1.38")
	ctx := t.Context()
	provider, err := resourceproviders.Create(ctx, client, resourceproviders.CreateOpts{
		Name: "storage", UUID: placementRoot,
	}).Extract()
	require.NoError(t, err)
	name := "shared-storage"
	renamed, err := resourceproviders.Update(ctx, client, provider.UUID, resourceproviders.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	disk := resourceproviders.Inventory{Total: 100, Reserved: 10, MinUnit: 1, MaxUnit: 50, StepSize: 1, AllocationRatio: 1}
	stocked, err := resourceproviders.UpdateInventories(ctx, client, provider.UUID, resourceproviders.UpdateInventoriesOpts{
		ResourceProviderGeneration: renamed.Generation,
		Inventories:                map[string]resourceproviders.Inventory{"DISK_GB": disk, "VCPU": disk},
	}).Extract()
	require.NoError(t, err)
	marked, err := resourceproviders.UpdateTraits(ctx, client, provider.UUID, resourceproviders.UpdateTraitsOpts{
		ResourceProviderGeneration: stocked.ResourceProviderGeneration, Traits: []string{"MISC_SHARES_VIA_AGGREGATE"},
	}).Extract()
	require.NoError(t, err)
	_, err = resourceproviders.UpdateAggregates(ctx, client, provider.UUID, resourceproviders.UpdateAggregatesOpts{
		ResourceProviderGeneration: &marked.ResourceProviderGeneration, Aggregates: []string{placementChild},
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, allocations.Update(ctx, client, placementOwner, allocations.UpdateOpts{
		Allocations: map[string]allocations.ProviderAllocationsOpts{
			provider.UUID: {Resources: map[string]int{"DISK_GB": 20}},
		},
		ProjectID: "project", UserID: "user", ConsumerType: "INSTANCE",
	}).ExtractErr())

	shown, err := resourceproviders.Get(ctx, client, provider.UUID).Extract()
	require.NoError(t, err)
	inventories, err := resourceproviders.GetInventories(ctx, client, provider.UUID).Extract()
	require.NoError(t, err)
	inventory, err := resourceproviders.GetInventory(ctx, client, provider.UUID, "DISK_GB").Extract()
	require.NoError(t, err)
	used, err := resourceproviders.GetUsages(ctx, client, provider.UUID).Extract()
	require.NoError(t, err)
	held, err := resourceproviders.GetAllocations(ctx, client, provider.UUID).Extract()
	require.NoError(t, err)
	required, err := resourceproviders.GetTraits(ctx, client, provider.UUID).Extract()
	require.NoError(t, err)
	grouped, err := resourceproviders.GetAggregates(ctx, client, provider.UUID).Extract()
	require.NoError(t, err)
	require.NoError(t, resourceproviders.DeleteInventory(ctx, client, provider.UUID, "VCPU").ExtractErr())
	requireNotFound(t, resourceproviders.GetInventory(ctx, client, provider.UUID, "VCPU").Err)

	assert.Equal(t, name, renamed.Name)
	assert.Equal(t, name, shown.Name)
	assert.Equal(t, provider.UUID, shown.RootProviderUUID)
	assert.NotEmpty(t, shown.Links)
	assert.Equal(t, map[string]resourceproviders.Inventory{"DISK_GB": disk, "VCPU": disk}, inventories.Inventories)
	assert.Equal(t, disk, inventory.Inventory)
	assert.Equal(t, shown.Generation, inventory.ResourceProviderGeneration)
	assert.Equal(t, map[string]int{"DISK_GB": 20, "VCPU": 0}, used.Usages)
	assert.Equal(t, map[string]resourceproviders.Allocation{
		placementOwner: {Resources: map[string]int{"DISK_GB": 20}},
	}, held.Allocations)
	assert.Equal(t, []string{"MISC_SHARES_VIA_AGGREGATE"}, required.Traits)
	assert.Equal(t, []string{placementChild}, grouped.Aggregates)
	require.NotNil(t, grouped.ResourceProviderGeneration)
	assert.Equal(t, shown.Generation, *grouped.ResourceProviderGeneration)
}
