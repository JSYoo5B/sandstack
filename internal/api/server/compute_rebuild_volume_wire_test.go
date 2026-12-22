package server_test

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type volumeBackedServer struct {
	instance *httptest.Server
	clients  bootClients
	token    string
	id       string
	rootID   string
	dataID   string
}

func bootVolumeBackedServer(t *testing.T) volumeBackedServer {
	t.Helper()
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID, BootIndex: 0,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	dataID := createDataVolume(t, instance, clients.volume, "data")
	_, err = volumeattach.Create(t.Context(), clients.compute, created.ID,
		volumeattach.CreateOpts{VolumeID: dataID}).Extract()
	require.NoError(t, err)
	return volumeBackedServer{
		instance: instance, clients: clients, token: provider.Token(), id: created.ID, rootID: rootID, dataID: dataID,
	}
}

func (s volumeBackedServer) uploadImage(t *testing.T, content string) string {
	t.Helper()
	client := imageClients(t, s.clients.compute.ProviderClient)[0]
	private := images.ImageVisibilityPrivate
	image, err := images.Create(t.Context(), client, images.CreateOpts{
		Name: "other", Visibility: &private, ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, imagedata.Upload(t.Context(), client, image.ID, strings.NewReader(content)).ExtractErr())
	return image.ID
}

func (s volumeBackedServer) rebuild(t *testing.T, version, imageID string) (int, []byte) {
	t.Helper()
	status, _, body := computeVersionCall(t, s.instance, s.token, version, http.MethodPost,
		"/servers/"+s.id+"/action", `{"rebuild":{"imageRef":"`+imageID+`"}}`)
	return status, body
}

func (s volumeBackedServer) attachment(t *testing.T, volumeID string) map[string]json.RawMessage {
	t.Helper()
	_, _, body := computeVersionCall(t, s.instance, s.token, "2.89", http.MethodGet,
		"/servers/"+s.id+"/os-volume_attachments/"+volumeID, "")
	return decodeComputeObject(t, body, "volumeAttachment")
}

func (s volumeBackedServer) volume(t *testing.T, id string) *volumes.Volume {
	t.Helper()
	volume, err := volumes.Get(t.Context(), s.clients.volume, id).Extract()
	require.NoError(t, err)
	return volume
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3823-L4037
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3733-L3803
func TestComputeRebuildVolumeBackedServerWire(t *testing.T) {
	server := bootVolumeBackedServer(t)
	other := server.uploadImage(t, qcow2Text("other bytes"))
	root, data := server.attachment(t, server.rootID), server.attachment(t, server.dataID)

	olderStatus, older := server.rebuild(t, "2.92", other)
	status, rebuilt := server.rebuild(t, "2.93", other)

	assert.Equal(t, http.StatusBadRequest, olderStatus, "%s", older)
	require.Equal(t, http.StatusAccepted, status, "%s", rebuilt)
	waitForServer(t, server.clients.compute, server.id, "ACTIVE")
	volume := server.volume(t, server.rootID)
	assert.Equal(t, "in-use", volume.Status)
	assert.Equal(t, other, volume.VolumeImageMetadata["image_id"])
	for volumeID, before := range map[string]map[string]json.RawMessage{server.rootID: root, server.dataID: data} {
		after := server.attachment(t, volumeID)
		assert.NotEqual(t, before["attachment_id"], after["attachment_id"])
		assert.Equal(t, before["bdm_uuid"], after["bdm_uuid"])
		assert.Equal(t, before["device"], after["device"])
		require.Len(t, server.volume(t, volumeID).Attachments, 1)
		assert.JSONEq(t, `"`+server.volume(t, volumeID).Attachments[0].AttachmentID+`"`, string(after["attachment_id"]))
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae2757e2a4833a2024bf978cf23f97f3405/cinder/volume/api.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3733-L3803
func TestComputeRebuildImageLargerThanVolumeWire(t *testing.T) {
	server := bootVolumeBackedServer(t)
	content := qcow2Bytes()
	binary.BigEndian.PutUint64(content[24:32], 2<<30)
	large := server.uploadImage(t, string(content))

	status, accepted := server.rebuild(t, "2.93", large)

	require.Equal(t, http.StatusAccepted, status, "%s", accepted)
	waitForServer(t, server.clients.compute, server.id, "ERROR")
	found, err := servers.Get(t.Context(), server.clients.compute, server.id).Extract()
	require.NoError(t, err)
	assert.Equal(t, "Build of instance "+server.id+" aborted: Failed to rebuild volume backed instance.",
		found.Fault.Message)
	assert.Equal(t, "reserved", server.volume(t, server.rootID).Status)
	assert.Equal(t, "reserved", server.volume(t, server.dataID).Status)
	assert.NotEqual(t, large, server.volume(t, server.rootID).VolumeImageMetadata["image_id"])
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py#L383-L388
func TestComputeRebuildRefusesVolumeNotInUseWire(t *testing.T) {
	server := bootVolumeBackedServer(t)
	other := server.uploadImage(t, qcow2Text("other bytes"))
	status, _, detaching := request(t, server.instance, http.MethodPost,
		strings.TrimPrefix(server.clients.volume.Endpoint, server.instance.URL)+"volumes/"+server.dataID+"/action",
		`{"os-begin_detaching":{}}`, map[string]string{"X-Auth-Token": server.token})
	require.Equal(t, http.StatusAccepted, status, "%s", detaching)

	status, refused := server.rebuild(t, "2.93", other)

	require.Equal(t, http.StatusBadRequest, status, "%s", refused)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid volume: volume '`+server.dataID+
		`' status must be 'in-use'. Currently in 'detaching' status"}}`, string(refused))
	assert.NotEqual(t, other, server.volume(t, server.rootID).VolumeImageMetadata["image_id"])
}
