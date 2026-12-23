package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/attachments"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2416-L2477
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5260-L5394
func TestGophercloudSharesMultiattachVolume(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	clients := newBootClients(t, f.instance)
	prepareBootNetwork(t, clients.network)
	ctx := t.Context()
	shared, err := volumetypes.Create(ctx, adminVolumeClient(t, f), volumetypes.CreateOpts{
		Name: "shared", ExtraSpecs: map[string]string{"multiattach": "<is> True"},
	}).Extract()
	require.NoError(t, err)
	volume, err := volumes.Create(ctx, clients.volume,
		volumes.CreateOpts{Size: 1, VolumeType: shared.Name}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+volume.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	first := bootImageServer(t, clients.compute, "first", fixtureImageID)
	second := bootImageServer(t, clients.compute, "second", fixtureImageID)
	clients.compute.Microversion = "2.60"
	clients.volume.Microversion = "3.54"
	state := func() *volumes.Volume {
		current, err := volumes.Get(ctx, clients.volume, volume.ID).Extract()
		require.NoError(t, err)
		return current
	}
	attach := func(serverID string) {
		_, err := volumeattach.Create(ctx, clients.compute, serverID,
			volumeattach.CreateOpts{VolumeID: volume.ID}).Extract()
		require.NoError(t, err)
	}

	attach(first)
	attach(second)
	managed, err := attachments.Create(ctx, clients.volume, attachments.CreateOpts{
		VolumeUUID: volume.ID, InstanceUUID: "33333333-3333-4333-8333-333333333333",
		Connector: map[string]any{"host": "bare-metal"},
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, attachments.Complete(ctx, clients.volume, managed.ID).ExtractErr())
	all := state()
	deleteErr := volumes.Delete(ctx, clients.volume, volume.ID, nil).ExtractErr()
	require.NoError(t, attachments.Delete(ctx, clients.volume, managed.ID).ExtractErr())
	require.NoError(t, volumeattach.Delete(ctx, clients.compute, first, volume.ID).ExtractErr())
	one := state()
	require.NoError(t, servers.Delete(ctx, clients.compute, second).ExtractErr())
	none := state()
	require.NoError(t, volumes.ChangeType(ctx, clients.volume, volume.ID,
		volumes.ChangeTypeOpts{NewType: "__DEFAULT__"}).ExtractErr())
	retyped := state()

	assert.True(t, all.Multiattach)
	assert.Equal(t, "in-use", all.Status)
	assert.Len(t, all.Attachments, 3)
	assert.True(t, gophercloud.ResponseCodeIs(deleteErr, http.StatusBadRequest), "%v", deleteErr)
	assert.Equal(t, "in-use", one.Status)
	require.Len(t, one.Attachments, 1)
	assert.Equal(t, second, one.Attachments[0].ServerID)
	assert.Equal(t, "available", none.Status)
	assert.Empty(t, none.Attachments)
	assert.False(t, retyped.Multiattach)
}
