package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/attachments"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listAttachments(t *testing.T, client *gophercloud.ServiceClient, opts attachments.ListOpts) []attachments.Attachment {
	t.Helper()
	pages, err := attachments.List(client, opts).AllPages(t.Context())
	require.NoError(t, err)
	result, err := attachments.ExtractAttachments(pages)
	require.NoError(t, err)
	return result
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/attachments.py#L52-L307
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2416-L2589
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L4867-L4986
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2666-L2706
func TestGophercloudManagesVolumeAttachments(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	storage.Microversion = "3.44"
	ctx := t.Context()
	readVolume := func() *volumes.Volume {
		t.Helper()
		volume, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
		require.NoError(t, err)
		return volume
	}

	_, missingInstanceErr := attachments.Create(ctx, storage, attachments.CreateOpts{
		VolumeUUID: fixtureVolumeID,
	}).Extract()
	created, err := attachments.Create(ctx, storage, attachments.CreateOpts{
		VolumeUUID: fixtureVolumeID, InstanceUUID: legacyInstanceID,
	}).Extract()
	require.NoError(t, err)
	reserved := readVolume()
	updated, err := attachments.Update(ctx, storage, created.ID, attachments.UpdateOpts{Connector: map[string]any{
		"host": "compute-1", "mountpoint": "/dev/vdb", "initiator": "iqn.2026-12.test:compute-1",
	}}).Extract()
	require.NoError(t, err)
	attaching, err := attachments.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)
	attachingVolume := readVolume()
	byVolume := listAttachments(t, storage, attachments.ListOpts{VolumeID: fixtureVolumeID})
	byStatus := listAttachments(t, storage, attachments.ListOpts{Status: "attaching"})
	storage.Microversion = "3.43"
	earlyCompleteErr := attachments.Complete(ctx, storage, created.ID).ExtractErr()
	storage.Microversion = "3.44"
	require.NoError(t, attachments.Complete(ctx, storage, created.ID).ExtractErr())
	attached, err := attachments.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)
	inUse := readVolume()
	require.NoError(t, attachments.Delete(ctx, storage, created.ID).ExtractErr())
	detached := readVolume()
	_, deletedErr := attachments.Get(ctx, storage, created.ID).Extract()
	storage.Microversion = "3.26"
	_, unsupportedErr := attachments.List(storage, nil).AllPages(ctx)

	assert.True(t, gophercloud.ResponseCodeIs(missingInstanceErr, http.StatusBadRequest), "%v", missingInstanceErr)
	assert.Equal(t, fixtureVolumeID, created.VolumeID)
	assert.Equal(t, legacyInstanceID, created.Instance)
	assert.Equal(t, "reserved", created.Status)
	assert.Equal(t, "null", created.AttachMode)
	assert.True(t, created.AttachedAt.IsZero())
	assert.True(t, created.DetachedAt.IsZero())
	assert.Empty(t, created.ConnectionInfo)
	assert.NotNil(t, created.ConnectionInfo)
	assert.Equal(t, "reserved", reserved.Status)
	assert.Empty(t, reserved.Attachments)
	assert.Equal(t, "reserved", updated.Status)
	assert.Equal(t, map[string]any{
		"driver_volume_type": "sandstack", "volume_id": fixtureVolumeID, "qos_specs": nil, "access_mode": "rw",
		"encrypted": false, "cacheable": false, "attachment_id": created.ID, "enforce_multipath": false,
	}, updated.ConnectionInfo)
	assert.Equal(t, "attaching", attaching.Status)
	assert.Equal(t, "rw", attaching.AttachMode)
	assert.False(t, attaching.AttachedAt.IsZero())
	assert.Equal(t, updated.ConnectionInfo, attaching.ConnectionInfo)
	assert.Equal(t, "attaching", attachingVolume.Status)
	assert.Empty(t, attachingVolume.Attachments)
	require.Len(t, byVolume, 1)
	assert.Equal(t, *attaching, byVolume[0])
	assert.Empty(t, byStatus)
	assert.True(t, gophercloud.ResponseCodeIs(earlyCompleteErr, http.StatusNotFound), "%v", earlyCompleteErr)
	assert.Equal(t, "attached", attached.Status)
	assert.Equal(t, "in-use", inUse.Status)
	require.Len(t, inUse.Attachments, 1)
	assert.Equal(t, created.ID, inUse.Attachments[0].AttachmentID)
	assert.Equal(t, legacyInstanceID, inUse.Attachments[0].ServerID)
	assert.Equal(t, "/dev/vdb", inUse.Attachments[0].Device)
	assert.Equal(t, attaching.AttachedAt, inUse.Attachments[0].AttachedAt)
	assert.Equal(t, "available", detached.Status)
	assert.Empty(t, detached.Attachments)
	assert.True(t, gophercloud.ResponseCodeIs(deletedErr, http.StatusNotFound), "%v", deletedErr)
	assert.True(t, gophercloud.ResponseCodeIs(unsupportedErr, http.StatusNotFound), "%v", unsupportedErr)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2591-L2664
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/attachments.py#L16-L57
func TestGophercloudListsComputeAttachmentsThroughCinder(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	storage, err := openstack.NewBlockStorageV3(provider, endpoint)
	require.NoError(t, err)
	storage.Microversion = "3.44"
	compute, err := openstack.NewComputeV2(provider, endpoint)
	require.NoError(t, err)
	ctx := t.Context()
	nova, err := volumeattach.Create(ctx, compute, fixtureServerID, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()
	require.NoError(t, err)

	listed := listAttachments(t, storage, attachments.ListOpts{InstanceID: fixtureServerID})
	require.Len(t, listed, 1)
	updated, updateErr := attachments.Update(ctx, storage, listed[0].ID, attachments.UpdateOpts{
		Connector: map[string]any{"host": "compute-1"},
	}).Extract()
	deleteErr := attachments.Delete(ctx, storage, listed[0].ID).ExtractErr()
	updatedVolume, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
	require.NoError(t, err)
	detachErr := volumeattach.Delete(ctx, compute, fixtureServerID, fixtureVolumeID).ExtractErr()
	require.NoError(t, attachments.Complete(ctx, storage, listed[0].ID).ExtractErr())
	computeView, err := volumeattach.Get(ctx, compute, fixtureServerID, fixtureVolumeID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "attached", listed[0].Status)
	assert.Equal(t, fixtureServerID, listed[0].Instance)
	assert.Equal(t, fixtureVolumeID, listed[0].VolumeID)
	assert.Equal(t, "rw", listed[0].AttachMode)
	assert.Equal(t, listed[0].ID, listed[0].ConnectionInfo["attachment_id"])
	require.NoError(t, updateErr)
	assert.Equal(t, "attached", updated.Status)
	assert.Equal(t, "attaching", updatedVolume.Status)
	assert.True(t, gophercloud.ResponseCodeIs(detachErr, http.StatusBadRequest), "%v", detachErr)
	assert.True(t, gophercloud.ResponseCodeIs(deleteErr, http.StatusConflict), "%v", deleteErr)
	assert.Equal(t, nova.ID, computeView.ID)
	assert.Equal(t, nova.Device, computeView.Device)
}
