package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const adminActionServerID = "0f3b6c1e-8a42-4d4f-9c55-3e2f1a7b9d60"

func completeVolumeControl(t *testing.T, f volumePolicyWireFixture, path string) {
	t.Helper()
	status, _, body := request(t, f.instance, http.MethodPut, path, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L586-L592
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L741-L777
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/snapshots/requests.go#L212-L295
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/backups/requests.go#L321-L366
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L38-L344
func TestGophercloudAdminActionsAcrossProjects(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	admin := adminVolumeClient(t, f)
	owner := ownerVolumeClient(t, f)
	ctx := t.Context()
	snapshot, err := snapshots.Create(ctx, owner, snapshots.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, snapshotControlPath(snapshot.ID, "complete-create"))
	backup, err := backups.Create(ctx, owner, backups.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, backupControlPath(backup.ID, "complete-create"))

	refused := volumes.ResetStatus(ctx, owner, fixtureVolumeID, volumes.ResetStatusOpts{Status: "error"}).ExtractErr()
	require.NoError(t, volumes.ResetStatus(ctx, admin, fixtureVolumeID, volumes.ResetStatusOpts{
		Status: "error", AttachStatus: "detached", MigrationStatus: "none",
	}).ExtractErr())
	resetVolume, err := volumes.Get(ctx, owner, fixtureVolumeID).Extract()
	require.NoError(t, err)
	require.NoError(t, snapshots.ResetStatus(ctx, admin, snapshot.ID, snapshots.ResetStatusOpts{
		Status: "error",
	}).ExtractErr())
	resetSnapshot, err := snapshots.Get(ctx, owner, snapshot.ID).Extract()
	require.NoError(t, err)
	require.NoError(t, backups.ResetStatus(ctx, admin, backup.ID, backups.ResetStatusOpts{Status: "error"}).ExtractErr())
	resetBackup, err := backups.Get(ctx, owner, backup.ID).Extract()
	require.NoError(t, err)

	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusForbidden), "%v", refused)
	assert.Equal(t, "error", resetVolume.Status)
	assert.Equal(t, "error", resetSnapshot.Status)
	assert.Equal(t, "error", resetBackup.Status)

	require.NoError(t, backups.ForceDelete(ctx, admin, backup.ID).ExtractErr())
	_, missingBackup := backups.Get(ctx, owner, backup.ID).Extract()
	require.NoError(t, snapshots.ForceDelete(ctx, admin, snapshot.ID).ExtractErr())
	_, missingSnapshot := snapshots.Get(ctx, owner, snapshot.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(missingBackup, http.StatusNotFound), "%v", missingBackup)
	assert.True(t, gophercloud.ResponseCodeIs(missingSnapshot, http.StatusNotFound), "%v", missingSnapshot)

	require.NoError(t, volumes.ResetStatus(ctx, admin, fixtureVolumeID, volumes.ResetStatusOpts{
		Status: "available",
	}).ExtractErr())
	require.NoError(t, volumes.Attach(ctx, owner, fixtureVolumeID, volumes.AttachOpts{
		MountPoint: "/dev/vdc", InstanceUUID: adminActionServerID, Mode: volumes.ReadWrite,
	}).ExtractErr())
	attached, err := volumes.Get(ctx, owner, fixtureVolumeID).Extract()
	require.NoError(t, err)
	_, err = admin.Post(ctx, admin.ServiceURL("volumes", fixtureVolumeID, "action"),
		map[string]any{"os-force_detach": map[string]any{"attachment_id": attached.Attachments[0].AttachmentID}},
		nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusAccepted}})
	require.NoError(t, err)
	detached, err := volumes.Get(ctx, owner, fixtureVolumeID).Extract()
	require.NoError(t, err)
	require.NoError(t, volumes.ForceDelete(ctx, admin, fixtureVolumeID).ExtractErr())
	_, missingVolume := volumes.Get(ctx, owner, fixtureVolumeID).Extract()

	assert.Equal(t, "in-use", attached.Status)
	assert.Equal(t, "available", detached.Status)
	assert.Empty(t, detached.Attachments)
	assert.True(t, gophercloud.ResponseCodeIs(missingVolume, http.StatusNotFound), "%v", missingVolume)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/snapshots/requests.go#L246-L282
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/snapshot_actions.py#L35-L95
func TestGophercloudSnapshotStatusUpdate(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owner := ownerVolumeClient(t, f)
	ctx := t.Context()
	snapshot, err := snapshots.Create(ctx, owner, snapshots.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)

	require.NoError(t, snapshots.UpdateStatus(ctx, owner, snapshot.ID, snapshots.UpdateStatusOpts{
		Status: "error", Progress: "70%",
	}).ExtractErr())
	updated, err := snapshots.Get(ctx, owner, snapshot.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "error", updated.Status)
}
