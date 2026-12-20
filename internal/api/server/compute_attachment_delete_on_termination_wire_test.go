package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createDataVolume(t *testing.T, instance *httptest.Server, client *gophercloud.ServiceClient, name string) string {
	t.Helper()
	volume, err := volumes.Create(t.Context(), client, volumes.CreateOpts{Name: name, Size: 1}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+volume.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	return volume.ID
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L44-L71
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L206-L212
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L36-L76
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L196-L276
func TestComputeAttachmentDeleteOnTerminationWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	ctx := t.Context()
	serverID := bootImageServer(t, clients.compute, "data", fixtureImageID)
	attachments := "/servers/" + serverID + "/os-volume_attachments"
	removable := createDataVolume(t, instance, clients.volume, "removable")
	kept := createDataVolume(t, instance, clients.volume, "kept")

	earlyStatus, earlyHeaders, early := computeVersionCall(t, instance, token, "2.78", http.MethodPost, attachments,
		`{"volumeAttachment":{"volumeId":"`+removable+`","delete_on_termination":true}}`)
	invalidStatus, invalidHeaders, invalid := computeVersionCall(t, instance, token, "2.79", http.MethodPost,
		attachments, `{"volumeAttachment":{"volumeId":"`+removable+`","delete_on_termination":"maybe"}}`)
	tagStatus, tagHeaders, tagged := computeVersionCall(t, instance, token, "2.79", http.MethodPost, attachments,
		`{"volumeAttachment":{"volumeId":"`+removable+`","tag":"a/b"}}`)
	earlyTagStatus, earlyTagHeaders, earlyTag := computeVersionCall(t, instance, token, "2.48", http.MethodPost,
		attachments, `{"volumeAttachment":{"volumeId":"`+removable+`","tag":"data"}}`)
	attachStatus, _, attached := computeVersionCall(t, instance, token, "2.79", http.MethodPost, attachments,
		`{"volumeAttachment":{"volumeId":"`+removable+`","delete_on_termination":"yes"}}`)
	clients.compute.Microversion = "2.79"
	keptAttachment, keptErr := volumeattach.Create(ctx, clients.compute, serverID, volumeattach.CreateOpts{
		VolumeID: kept,
	}).Extract()
	_, _, listed := computeVersionCall(t, instance, token, "2.79", http.MethodGet, attachments, "")
	_, _, olderListed := computeVersionCall(t, instance, token, "2.78", http.MethodGet, attachments, "")
	shown, shownErr := servers.Get(ctx, clients.compute, serverID).Extract()

	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute volumeAttachment. Value: {'volumeId': '"+removable+
			"', 'delete_on_termination': True}. Additional properties are not allowed "+
			"('delete_on_termination' was unexpected)", earlyStatus, earlyHeaders, early)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute delete_on_termination. Value: maybe. 'maybe' is not one of "+
			"[True, 'True', 'TRUE', 'true', '1', 'ON', 'On', 'on', 'YES', 'Yes', 'yes', "+
			"False, 'False', 'FALSE', 'false', '0', 'OFF', 'Off', 'off', 'NO', 'No', 'no']",
		invalidStatus, invalidHeaders, invalid)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute tag. Value: a/b. 'a/b' does not match '^[^,/]*$'",
		tagStatus, tagHeaders, tagged)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute volumeAttachment. Value: {'volumeId': '"+removable+
			"', 'tag': 'data'}. Additional properties are not allowed ('tag' was unexpected)",
		earlyTagStatus, earlyTagHeaders, earlyTag)
	require.Equal(t, http.StatusOK, attachStatus, "%s", attached)
	assert.JSONEq(t, `true`, string(decodeComputeObject(t, attached, "volumeAttachment")["delete_on_termination"]))
	require.NoError(t, keptErr)
	require.NotNil(t, keptAttachment.DeleteOnTermination)
	assert.False(t, *keptAttachment.DeleteOnTermination)
	flags := map[string]string{}
	for _, item := range decodeComputeList(t, listed, "volumeAttachments") {
		flags[string(item["volumeId"])] = string(item["delete_on_termination"])
	}
	assert.Equal(t, map[string]string{`"` + removable + `"`: `true`, `"` + kept + `"`: `false`}, flags)
	for _, item := range decodeComputeList(t, olderListed, "volumeAttachments") {
		assert.NotContains(t, item, "delete_on_termination")
	}
	require.NoError(t, shownErr)
	assert.ElementsMatch(t, []servers.AttachedVolume{{ID: removable}, {ID: kept}}, shown.AttachedVolumes)
	_, _, detail := computeVersionCall(t, instance, token, "2.79", http.MethodGet, "/servers/"+serverID, "")
	var attachedVolumes []struct {
		ID                  string `json:"id"`
		DeleteOnTermination bool   `json:"delete_on_termination"`
	}
	require.NoError(t, json.Unmarshal(
		decodeComputeObject(t, detail, "server")["os-extended-volumes:volumes_attached"], &attachedVolumes))
	volumeFlags := map[string]bool{}
	for _, volume := range attachedVolumes {
		volumeFlags[volume.ID] = volume.DeleteOnTermination
	}
	assert.Equal(t, map[string]bool{removable: true, kept: false}, volumeFlags)

	deleteErr := servers.Delete(ctx, clients.compute, serverID).ExtractErr()

	require.NoError(t, deleteErr)
	_, removedErr := volumes.Get(ctx, clients.volume, removable).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(removedErr, http.StatusNotFound), "%v", removedErr)
	released, err := volumes.Get(ctx, clients.volume, kept).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", released.Status)
}
