package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func completeVolumeResource(t *testing.T, f volumePolicyWireFixture, collection, id string) {
	t.Helper()
	status, _, data := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/"+collection+"/"+id+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", data)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/backups.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_actions.py
func TestGophercloudVolumeBackupAndUploadOptions(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	ctx := t.Context()
	owner := ownerVolumeClient(t, f)
	admin := adminVolumeClient(t, f)
	admin.Microversion, owner.Microversion = "3.51", "3.51"
	volume, err := volumes.Create(ctx, owner, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	completeVolumeResource(t, f, "volumes", volume.ID)
	snapshot, err := snapshots.Create(ctx, owner, snapshots.CreateOpts{
		VolumeID: volume.ID, Metadata: map[string]string{"taken": "nightly"},
	}).Extract()
	require.NoError(t, err)
	completeVolumeResource(t, f, "snapshots", snapshot.ID)

	created, err := backups.Create(ctx, owner, backups.CreateOpts{
		VolumeID: volume.ID, SnapshotID: snapshot.ID, Container: "archive", AvailabilityZone: "nova",
		Metadata: map[string]string{"tier": "cold"},
	}).Extract()
	require.NoError(t, err)
	completeVolumeResource(t, f, "backups", created.ID)
	backup, err := backups.Get(ctx, admin, created.ID).Extract()
	require.NoError(t, err)
	stored, err := snapshots.Get(ctx, owner, snapshot.ID).Extract()
	require.NoError(t, err)
	uploaded, err := volumes.UploadImage(ctx, owner, volume.ID, volumes.UploadImageOpts{
		ImageName: "uploaded", ContainerFormat: "bare", DiskFormat: "raw",
		Visibility: "shared", Protected: true,
	}).Extract()
	require.NoError(t, err)
	imageClient, err := openstack.NewImageV2(authenticate(t, f.instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	image, err := images.Get(ctx, imageClient, uploaded.ImageID).Extract()
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"taken": "nightly"}, stored.Metadata)
	assert.Equal(t, snapshot.ID, backup.SnapshotID)
	assert.Equal(t, "archive", backup.Container)
	require.NotNil(t, backup.AvailabilityZone)
	assert.Equal(t, "nova", *backup.AvailabilityZone)
	require.NotNil(t, backup.Metadata)
	assert.Equal(t, map[string]string{"tier": "cold"}, *backup.Metadata)
	assert.Equal(t, images.ImageVisibilityShared, image.Visibility)
	assert.True(t, image.Protected)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quotas.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_type_encryption.py
func TestGophercloudVolumeQuotaAndEncryptionOptions(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	ctx := t.Context()
	admin := adminVolumeClient(t, f)
	volumeType, err := volumetypes.Create(ctx, admin, volumetypes.CreateOpts{Name: "sealed"}).Extract()
	require.NoError(t, err)
	encryption, err := volumetypes.CreateEncryption(ctx, admin, volumeType.ID, volumetypes.CreateEncryptionOpts{
		KeySize: 256, Provider: "luks", ControlLocation: "front-end", Cipher: "aes-xts-plain64",
	}).Extract()
	require.NoError(t, err)

	_, err = volumetypes.UpdateEncryption(ctx, admin, volumeType.ID, encryption.EncryptionID,
		volumetypes.UpdateEncryptionOpts{
			KeySize: 128, Provider: "plain", ControlLocation: "back-end", Cipher: "aes-cbc-essiv",
		}).Extract()
	require.NoError(t, err)
	updated, err := volumetypes.GetEncryption(ctx, admin, volumeType.ID).Extract()
	require.NoError(t, err)
	ten := 10
	quota, err := quotasets.Update(ctx, admin, f.project, quotasets.UpdateOpts{
		PerVolumeGigabytes: &ten, Backups: &ten, BackupGigabytes: &ten, Groups: &ten,
		Extra: map[string]any{"volumes_sealed": 3},
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, 128, updated.KeySize)
	assert.Equal(t, "back-end", updated.ControlLocation)
	assert.Equal(t, "plain", updated.Provider)
	assert.Equal(t, "aes-cbc-essiv", updated.Cipher)
	assert.Equal(t, 10, quota.PerVolumeGigabytes)
	assert.Equal(t, 10, quota.Backups)
	assert.Equal(t, 10, quota.BackupGigabytes)
	assert.Equal(t, 10, quota.Groups)
	assert.EqualValues(t, 3, quota.Extra["volumes_sealed"])
}
