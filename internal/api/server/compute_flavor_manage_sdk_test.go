package server_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func adminComputeClient(t *testing.T, instance *httptest.Server, microversion string) *gophercloud.ServiceClient {
	t.Helper()
	return &gophercloud.ServiceClient{
		ProviderClient: &gophercloud.ProviderClient{TokenID: issueAdminToken(t, instance, "").ID},
		Endpoint:       instance.URL + computePath + "/",
		Type:           "compute",
		Microversion:   microversion,
	}
}

func extractFlavorIDs(t *testing.T, client *gophercloud.ServiceClient, opts flavors.ListOpts) []string {
	t.Helper()
	pages, err := flavors.ListDetail(client, opts).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := flavors.ExtractFlavors(pages)
	require.NoError(t, err)
	ids := make([]string, len(listed))
	for i, flavor := range listed {
		ids[i] = flavor.ID
	}
	return ids
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L43-L139
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavor_access.py#L39-L127
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors_extraspecs.py#L71-L149
func TestGophercloudAdministratorManagesPrivateFlavor(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	keepTwoFlavors(t, instance)
	ctx := t.Context()
	admin := adminComputeClient(t, instance, "2.55")
	provider := authenticate(t, instance)
	memberProject := tokenProjectID(t, provider)
	member, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	other, err := openstack.NewComputeV2(authenticateSecond(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	disk, swap := 5, 128
	private := false

	created, err := flavors.Create(ctx, admin, flavors.CreateOpts{
		Name: "private.small", RAM: 1024, VCPUs: 2, Disk: &disk, Swap: &swap,
		IsPublic: &private, Description: "staging only",
	}).Extract()
	require.NoError(t, err)
	assert.NotEmpty(t, created.ID)
	assert.Equal(t, "staging only", created.Description)
	assert.False(t, created.IsPublic)
	assert.Equal(t, 128, created.Swap)
	_, err = flavors.Get(ctx, member, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	updated, err := flavors.Update(ctx, admin, created.ID, flavors.UpdateOpts{Description: "granted"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "granted", updated.Description)
	granted, err := flavors.AddAccess(ctx, admin, created.ID, flavors.AddAccessOpts{Tenant: memberProject}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []flavors.FlavorAccess{{FlavorID: created.ID, TenantID: memberProject}}, granted)
	pages, err := flavors.ListAccesses(admin, created.ID).AllPages(ctx)
	require.NoError(t, err)
	accesses, err := flavors.ExtractAccesses(pages)
	require.NoError(t, err)
	assert.Equal(t, granted, accesses)

	specs, err := flavors.CreateExtraSpecs(ctx, admin, created.ID, flavors.ExtraSpecsOpts{
		"hw:cpu_policy": "dedicated", "quota:disk_read_iops_sec": "100",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"hw:cpu_policy": "dedicated", "quota:disk_read_iops_sec": "100"}, specs)
	spec, err := flavors.UpdateExtraSpec(ctx, admin, created.ID, flavors.ExtraSpecsOpts{
		"hw:cpu_policy": "shared",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"hw:cpu_policy": "shared"}, spec)
	require.NoError(t, flavors.DeleteExtraSpec(ctx, admin, created.ID, "quota:disk_read_iops_sec").ExtractErr())

	visible, err := flavors.Get(ctx, member, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "private.small", visible.Name)
	memberSpecs, err := flavors.ListExtraSpecs(ctx, member, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"hw:cpu_policy": "shared"}, memberSpecs)
	assert.Equal(t, slices.Sorted(slices.Values([]string{"1", "2", created.ID})),
		extractFlavorIDs(t, member, flavors.ListOpts{}))
	assert.Equal(t, []string{"1", "2"}, extractFlavorIDs(t, other, flavors.ListOpts{}))
	assert.Equal(t, []string{created.ID}, extractFlavorIDs(t, admin, flavors.ListOpts{AccessType: flavors.PrivateAccess}))
	booted, err := servers.Create(ctx, member, servers.CreateOpts{
		Name: "private-flavor", ImageRef: fixtureImageID, FlavorRef: created.ID,
	}, nil).Extract()
	require.NoError(t, err)
	_, err = servers.Create(ctx, other, servers.CreateOpts{
		Name: "refused-flavor", ImageRef: fixtureImageID, FlavorRef: created.ID,
	}, nil).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	revoked, err := flavors.RemoveAccess(ctx, admin, created.ID, flavors.RemoveAccessOpts{Tenant: memberProject}).Extract()
	require.NoError(t, err)
	assert.Empty(t, revoked)
	_, err = flavors.Get(ctx, member, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	require.NoError(t, flavors.Delete(ctx, admin, created.ID).ExtractErr())
	_, err = flavors.Get(ctx, admin, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	shown, err := servers.Get(ctx, member, booted.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.ID, shown.Flavor["id"])
}
