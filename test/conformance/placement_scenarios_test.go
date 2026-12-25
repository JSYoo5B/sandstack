package conformance

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/allocations"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/resourceclasses"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/resourceproviders"
	"github.com/gophercloud/gophercloud/v2/openstack/placement/v1/traits"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func placementProviders(t *testing.T, env *Env) {
	env.RequireService("placement", openstack.NewPlacementV1)
	client := env.Admin().Placement("1.36")
	ctx := env.Ctx()
	custom := "CUSTOM_" + strings.ToUpper(strings.ReplaceAll(env.Name("gold"), "-", "_"))

	require.NoError(t, resourceclasses.Create(ctx, client, resourceclasses.CreateOpts{Name: custom}).ExtractErr())
	env.Cleanup("resource class "+custom, func(ctx context.Context) error {
		return resourceclasses.Delete(ctx, client, custom).ExtractErr()
	})
	require.NoError(t, traits.Create(ctx, client, custom).ExtractErr())
	env.Cleanup("trait "+custom, func(ctx context.Context) error {
		return traits.Delete(ctx, client, custom).ExtractErr()
	})
	root := createResourceProvider(t, env, resourceproviders.CreateOpts{Name: env.Name("root")})
	child := createResourceProvider(t, env, resourceproviders.CreateOpts{
		Name: env.Name("child"), ParentProviderUUID: root.UUID,
	})
	assert.Equal(t, root.UUID, child.RootProviderUUID)

	stocked, err := resourceproviders.UpdateInventories(ctx, client, child.UUID, resourceproviders.UpdateInventoriesOpts{
		ResourceProviderGeneration: child.Generation,
		Inventories: map[string]resourceproviders.Inventory{
			custom: {Total: 10, MinUnit: 1, MaxUnit: 10, StepSize: 1, AllocationRatio: 1},
		},
	}).Extract()
	require.NoError(t, err)
	marked, err := resourceproviders.UpdateTraits(ctx, client, child.UUID, resourceproviders.UpdateTraitsOpts{
		ResourceProviderGeneration: stocked.ResourceProviderGeneration, Traits: []string{custom},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{custom}, marked.Traits)

	pages, err := resourceproviders.List(client, resourceproviders.ListOpts{
		InTree: root.UUID, Required: custom, Resources: custom + ":3",
	}).AllPages(ctx)
	require.NoError(t, err)
	found, err := resourceproviders.ExtractResourceProviders(pages)
	require.NoError(t, err)
	assert.Len(t, found, 1)
	pages, err = traits.List(client, traits.ListOpts{Name: "in:" + custom}).AllPages(ctx)
	require.NoError(t, err)
	names, err := traits.ExtractTraits(pages)
	require.NoError(t, err)
	assert.Equal(t, []string{custom}, names)

	consumer := placementConsumerID()
	env.Cleanup("allocations of "+consumer, func(ctx context.Context) error {
		return allocations.Delete(ctx, client, consumer).ExtractErr()
	})
	require.NoError(t, allocations.Update(ctx, client, consumer, allocations.UpdateOpts{
		Allocations: map[string]allocations.ProviderAllocationsOpts{child.UUID: {Resources: map[string]int{custom: 2}}},
		ProjectID:   env.Primary().ProjectID(), UserID: env.Primary().UserID(),
	}).ExtractErr())
	claimed, err := allocations.Get(ctx, client, consumer).Extract()
	require.NoError(t, err)
	assert.Len(t, claimed.Allocations, 1)

	_, duplicateErr := resourceproviders.Create(ctx, client, resourceproviders.CreateOpts{
		Name: env.Name("root"),
	}).Extract()
	assertStatusCode(t, duplicateErr, http.StatusConflict)
	_, staleErr := resourceproviders.UpdateTraits(ctx, client, child.UUID, resourceproviders.UpdateTraitsOpts{
		ResourceProviderGeneration: child.Generation, Traits: []string{},
	}).Extract()
	assertStatusCode(t, staleErr, http.StatusConflict)
	assertStatusCode(t, traits.Delete(ctx, client, custom).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, resourceclasses.Delete(ctx, client, custom).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, resourceproviders.Delete(ctx, client, child.UUID).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, resourceproviders.Delete(ctx, client, root.UUID).ExtractErr(), http.StatusConflict)
	assertStatusCode(t,
		resourceclasses.Create(ctx, client, resourceclasses.CreateOpts{Name: "UNPREFIXED"}).ExtractErr(),
		http.StatusBadRequest)

	require.NoError(t, allocations.Delete(ctx, client, consumer).ExtractErr())
}

func createResourceProvider(
	t *testing.T, env *Env, opts resourceproviders.CreateOpts,
) *resourceproviders.ResourceProvider {
	t.Helper()
	client := env.Admin().Placement("1.36")
	provider, err := resourceproviders.Create(env.Ctx(), client, opts).Extract()
	require.NoError(t, err)
	env.Cleanup("resource provider "+provider.UUID, func(ctx context.Context) error {
		return resourceproviders.Delete(ctx, client, provider.UUID).ExtractErr()
	})
	return provider
}

func placementConsumerID() string {
	raw := randomBytes(16)
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:])
}
