package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3823-L4037
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3733-L3803
func TestComputeRebuildVolumeBackedServerWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	token := provider.Token()
	rootID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID, BootIndex: 0,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	imageClient := imageClients(t, clients.compute.ProviderClient)[0]
	private := images.ImageVisibilityPrivate
	image, err := images.Create(ctx, imageClient, images.CreateOpts{
		Name: "other", Visibility: &private, ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, imagedata.Upload(ctx, imageClient, image.ID, strings.NewReader(qcow2Text("other bytes"))).ExtractErr())
	other := image.ID
	action := "/servers/" + created.ID + "/action"
	body := `{"rebuild":{"imageRef":"` + other + `"}}`

	olderStatus, _, older := computeVersionCall(t, instance, token, "2.92", http.MethodPost, action, body)
	status, _, rebuilt := computeVersionCall(t, instance, token, "2.93", http.MethodPost, action, body)

	assert.Equal(t, http.StatusBadRequest, olderStatus, "%s", older)
	require.Equal(t, http.StatusAccepted, status, "%s", rebuilt)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	root, err := volumes.Get(ctx, clients.volume, rootID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "in-use", root.Status)
	assert.Equal(t, other, root.VolumeImageMetadata["image_id"])
}
