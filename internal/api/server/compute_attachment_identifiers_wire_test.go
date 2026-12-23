package server_test

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L36-L76
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L112-L201
func TestComputeAttachmentIdentifiersWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	serverID := bootImageServer(t, clients.compute, "data", fixtureImageID)
	attachments := "/servers/" + serverID + "/os-volume_attachments"
	volumeID := createDataVolume(t, instance, clients.volume, "data")
	keys := []string{"volumeId", "serverId", "device", "tag", "delete_on_termination", "attachment_id", "bdm_uuid"}

	status, _, attached := computeVersionCall(t, instance, token, "2.89", http.MethodPost, attachments,
		`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
	require.Equal(t, http.StatusOK, status, "%s", attached)
	_, _, shown := computeVersionCall(t, instance, token, "2.89", http.MethodGet, attachments+"/"+volumeID, "")
	_, _, listed := computeVersionCall(t, instance, token, "2.89", http.MethodGet, attachments, "")
	_, _, older := computeVersionCall(t, instance, token, "2.88", http.MethodGet, attachments+"/"+volumeID, "")

	assert.Contains(t, decodeComputeObject(t, attached, "volumeAttachment"), "id")
	assert.NotContains(t, decodeComputeObject(t, attached, "volumeAttachment"), "bdm_uuid")
	view := decodeComputeObject(t, shown, "volumeAttachment")
	assert.ElementsMatch(t, keys, slices.Collect(maps.Keys(view)))
	items := decodeComputeList(t, listed, "volumeAttachments")
	require.Len(t, items, 1)
	assert.Equal(t, view, items[0])
	assert.Contains(t, decodeComputeObject(t, older, "volumeAttachment"), "id")
	assert.NotContains(t, decodeComputeObject(t, older, "volumeAttachment"), "attachment_id")

	clients.compute.Microversion = "2.89"
	extracted, err := volumeattach.Get(t.Context(), clients.compute, serverID, volumeID).Extract()

	require.NoError(t, err)
	assert.Equal(t, volumeID, extracted.VolumeID)
	assert.Empty(t, extracted.ID)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L156-L201
func TestComputeAttachmentWritesIgnoreQueryWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	serverID := bootImageServer(t, clients.compute, "data", fixtureImageID)
	attachments := "/servers/" + serverID + "/os-volume_attachments"
	volumeID := createDataVolume(t, instance, clients.volume, "data")

	attached, _, body := computeVersionCall(t, instance, token, "2.102", http.MethodPost, attachments+"?unknown=1",
		`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
	detached, _, refusal := computeVersionCall(t, instance, token, "2.102", http.MethodDelete,
		attachments+"/"+volumeID+"?unknown=1", "")

	assert.Equal(t, http.StatusAccepted, attached, "%s", body)
	assert.Equal(t, http.StatusAccepted, detached, "%s", refusal)
}
