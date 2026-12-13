package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func adminVolumeClient(t *testing.T, f volumePolicyWireFixture) *gophercloud.ServiceClient {
	t.Helper()
	provider := &gophercloud.ProviderClient{HTTPClient: *http.DefaultClient}
	provider.SetToken(f.admin["X-Auth-Token"])
	return &gophercloud.ServiceClient{
		ProviderClient: provider,
		Endpoint:       f.instance.URL + volumePath + "/" + f.adminProject + "/",
		ResourceBase:   f.instance.URL + volumePath + "/" + f.adminProject + "/",
		Type:           "block-storage",
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumetypes/requests.go
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/types_manage.py#L54-L181
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_type_access.py#L38-L122
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/types_extra_specs.py#L62-L181
func TestGophercloudAdminManagesVolumeTypes(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	private := false

	created, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{
		Name: "gold", Description: "fast", IsPublic: &private,
		ExtraSpecs: map[string]string{"volume_backend_name": "lvm"},
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, volumetypes.AddAccess(ctx, client, created.ID, volumetypes.AddAccessOpts{
		Project: f.project,
	}).ExtractErr())
	pages, err := volumetypes.ListAccesses(client, created.ID).AllPages(ctx)
	require.NoError(t, err)
	accesses, err := volumetypes.ExtractAccesses(pages)
	require.NoError(t, err)
	specs, err := volumetypes.CreateExtraSpecs(ctx, client, created.ID, volumetypes.ExtraSpecsOpts{
		"replication_enabled": "<is> True",
	}).Extract()
	require.NoError(t, err)
	updatedSpec, err := volumetypes.UpdateExtraSpec(ctx, client, created.ID, volumetypes.ExtraSpecsOpts{
		"replication_enabled": "<is> False",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, volumetypes.DeleteExtraSpec(ctx, client, created.ID, "volume_backend_name").ExtractErr())
	name := "platinum"
	updated, err := volumetypes.Update(ctx, client, created.ID, volumetypes.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	shown, err := volumetypes.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	require.NoError(t, volumetypes.RemoveAccess(ctx, client, created.ID, volumetypes.RemoveAccessOpts{
		Project: f.project,
	}).ExtractErr())
	require.NoError(t, volumetypes.Delete(ctx, client, created.ID).ExtractErr())
	_, missing := volumetypes.Get(ctx, client, created.ID).Extract()

	assert.Equal(t, "gold", created.Name)
	assert.False(t, created.IsPublic)
	assert.Equal(t, map[string]string{"volume_backend_name": "lvm"}, created.ExtraSpecs)
	assert.Equal(t, []volumetypes.VolumeTypeAccess{{VolumeTypeID: created.ID, ProjectID: f.project}}, accesses)
	assert.Equal(t, map[string]string{"replication_enabled": "<is> True"}, specs)
	assert.Equal(t, map[string]string{"replication_enabled": "<is> False"}, updatedSpec)
	assert.Equal(t, "platinum", updated.Name)
	assert.Equal(t, map[string]string{"replication_enabled": "<is> False"}, shown.ExtraSpecs)
	assert.True(t, gophercloud.ResponseCodeIs(missing, http.StatusNotFound), "%v", missing)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/quotasets/requests.go
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quotas.py#L90-L160
func TestGophercloudAdminUpdatesAndDeletesQuotaSets(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	volumesLimit, gigabytes := 1, 50

	updated, err := quotasets.Update(ctx, client, f.project, quotasets.UpdateOpts{
		Volumes: &volumesLimit, Gigabytes: &gigabytes,
		Extra: map[string]any{"volumes_standard": 3},
	}).Extract()
	require.NoError(t, err)
	shown, err := quotasets.Get(ctx, client, f.project).Extract()
	require.NoError(t, err)
	_, overLimit := volumes.Create(ctx, ownerVolumeClient(t, f), volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, quotasets.Delete(ctx, client, f.project).ExtractErr())
	restored, err := quotasets.Get(ctx, client, f.project).Extract()
	require.NoError(t, err)

	assert.Equal(t, 1, updated.Volumes)
	assert.Equal(t, 50, updated.Gigabytes)
	assert.Equal(t, f.project, shown.ID)
	assert.Equal(t, 1, shown.Volumes)
	assert.EqualValues(t, 3, shown.Extra["volumes_standard"])
	assert.True(t, gophercloud.ResponseCodeIs(overLimit, http.StatusRequestEntityTooLarge), "%v", overLimit)
	assert.Equal(t, 10, restored.Volumes)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L154-L221
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/backups.py#L24-L40
func TestGophercloudAdminListsAllTenants(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	client.Microversion = "3.18"
	ctx := t.Context()

	own, err := volumes.List(client, volumes.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	ownVolumes, err := volumes.ExtractVolumes(own)
	require.NoError(t, err)
	all, err := volumes.List(client, volumes.ListOpts{AllTenants: true}).AllPages(ctx)
	require.NoError(t, err)
	allVolumes, err := volumes.ExtractVolumes(all)
	require.NoError(t, err)
	backupPages, err := backups.List(client, backups.ListOpts{AllTenants: true}).AllPages(ctx)
	require.NoError(t, err)
	allBackups, err := backups.ExtractBackups(backupPages)
	require.NoError(t, err)

	assert.Empty(t, ownVolumes)
	require.Len(t, allVolumes, 1)
	assert.Equal(t, fixtureVolumeID, allVolumes[0].ID)
	assert.Equal(t, f.project, allVolumes[0].TenantID)
	assert.Empty(t, allBackups)
}

func ownerVolumeClient(t *testing.T, f volumePolicyWireFixture) *gophercloud.ServiceClient {
	t.Helper()
	provider := &gophercloud.ProviderClient{HTTPClient: *http.DefaultClient}
	provider.SetToken(f.owner["X-Auth-Token"])
	return &gophercloud.ServiceClient{
		ProviderClient: provider,
		Endpoint:       f.instance.URL + volumePath + "/" + f.project + "/",
		ResourceBase:   f.instance.URL + volumePath + "/" + f.project + "/",
		Type:           "block-storage",
	}
}
