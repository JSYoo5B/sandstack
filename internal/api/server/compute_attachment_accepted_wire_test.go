package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L195-L261
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/manager.py#L2287-L2425
func TestNovaAcceptedVolumeAttachmentWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	ctx := t.Context()
	serverID := bootImageServer(t, clients.compute, "data", fixtureImageID)
	attachments := "/servers/" + serverID + "/os-volume_attachments"
	data := createDataVolume(t, instance, clients.volume, "data")
	spare := createDataVolume(t, instance, clients.volume, "spare")
	creating, err := volumes.Create(ctx, clients.volume, volumes.CreateOpts{Name: "new", Size: 1}, nil).Extract()
	require.NoError(t, err)
	attach := func(volumeID, extra string) (int, http.Header, []byte) {
		return computeVersionCall(t, instance, token, "2.101", http.MethodPost, attachments,
			`{"volumeAttachment":{"volumeId":"`+volumeID+`"`+extra+`}}`)
	}

	status, headers, body := attach(data, `,"device":"/dev/vdc"`)
	occupiedStatus, _, occupied := attach(spare, `,"device":"/dev/vdc"`)
	stateStatus, _, state := attach(creating.ID, "")
	duplicateStatus, duplicateHeaders, duplicate := attach(data, "")
	missingStatus, missingHeaders, missing := attach(fixtureServerID, "")
	_, _, listed := computeVersionCall(t, instance, token, "2.101", http.MethodGet, attachments, "")
	attached, attachedErr := volumes.Get(ctx, clients.volume, data).Extract()
	other, otherErr := volumes.Get(ctx, clients.volume, spare).Extract()
	_, _, actions := computeVersionCall(t, instance, token, "2.101", http.MethodGet,
		"/servers/"+serverID+"/os-instance-actions", "")

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	assert.Equal(t, "compute 2.101", headers.Get("OpenStack-API-Version"))
	for _, accepted := range []struct {
		status int
		body   []byte
	}{{occupiedStatus, occupied}, {stateStatus, state}} {
		assert.Equal(t, http.StatusAccepted, accepted.status, "%s", accepted.body)
		assert.Empty(t, accepted.body)
	}
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid volume: volume "+data+" is already attached to instances: "+serverID,
		duplicateStatus, duplicateHeaders, duplicate)
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"Volume "+fixtureServerID+" could not be found.", missingStatus, missingHeaders, missing)
	items := decodeComputeList(t, listed, "volumeAttachments")
	require.Len(t, items, 2)
	devices := map[string]string{}
	for _, item := range items {
		devices[strings.Trim(string(item["volumeId"]), `"`)] = strings.Trim(string(item["device"]), `"`)
	}
	assert.Equal(t, map[string]string{data: "/dev/vdb", spare: "/dev/vdc"}, devices)
	require.NoError(t, attachedErr)
	assert.Equal(t, "in-use", attached.Status)
	require.NoError(t, otherErr)
	assert.Equal(t, "in-use", other.Status)
	recorded := 0
	for _, action := range decodeComputeList(t, actions, "instanceActions") {
		if string(action["action"]) == `"attach_volume"` {
			recorded++
		}
	}
	assert.Equal(t, 2, recorded)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/volumeattach/requests.go#L47-L61
func TestGophercloudRejectsAcceptedVolumeAttachment(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	ctx := t.Context()
	serverID := bootImageServer(t, clients.compute, "data", fixtureImageID)
	volumeID := createDataVolume(t, instance, clients.volume, "data")
	clients.compute.Microversion = "2.101"

	createErr := volumeattach.Create(ctx, clients.compute, serverID, volumeattach.CreateOpts{VolumeID: volumeID}).Err
	attachment, getErr := volumeattach.Get(ctx, clients.compute, serverID, volumeID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(createErr, http.StatusAccepted), "%v", createErr)
	require.NoError(t, getErr)
	assert.Equal(t, volumeID, attachment.VolumeID)
}
