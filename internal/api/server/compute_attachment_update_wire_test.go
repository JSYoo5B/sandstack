package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L73-L104
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L280-L388
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/volumes_attachments.py#L58-L86
func TestComputeAttachmentUpdateWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	serverID := bootImageServer(t, clients.compute, "updated", fixtureImageID)
	volumeID := createDataVolume(t, instance, clients.volume, "data")
	unattachedID := createDataVolume(t, instance, clients.volume, "loose")
	collection := "/servers/" + serverID + "/os-volume_attachments"
	attachStatus, _, attached := computeVersionCall(t, instance, member, "2.79", http.MethodPost, collection,
		`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
	require.Equal(t, http.StatusOK, attachStatus, "%s", attached)
	item := collection + "/" + volumeID
	update := func(token, version, fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, version, http.MethodPut, item,
			`{"volumeAttachment":{"volumeId":"`+volumeID+`"`+fields+`}}`)
	}

	for _, test := range []struct {
		name    string
		fields  string
		status  int
		kind    string
		message string
	}{
		{"device", `,"device":"/dev/vdz"`, http.StatusBadRequest, "badRequest", "The device property is not mutable"},
		{"id", `,"id":"` + unattachedID + `"`, http.StatusBadRequest, "badRequest", "The id property is not mutable"},
		{"server", `,"serverId":"` + fixtureServerID + `"`, http.StatusBadRequest, "badRequest",
			"The serverId property is not mutable"},
		{"tag", `,"tag":"data"`, http.StatusBadRequest, "badRequest", "The tag property is not mutable"},
		{"unknown field", `,"foo":1`, http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute volumeAttachment. Value: {'volumeId': '" + volumeID +
				"', 'foo': 1}. Additional properties are not allowed ('foo' was unexpected)"},
		{"invalid flag", `,"delete_on_termination":"maybe"`, http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute delete_on_termination. Value: maybe. 'maybe' is not one of " +
				"[True, 'True', 'TRUE', 'true', '1', 'ON', 'On', 'on', 'YES', 'Yes', 'yes', " +
				"False, 'False', 'FALSE', 'false', '0', 'OFF', 'Off', 'off', 'NO', 'No', 'no']"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := update(member, "2.85", test.fields)

			requireNovaMessage(t, test.status, test.kind, test.message, status, headers, body)
		})
	}
	missingStatus, missingHeaders, missing := computeVersionCall(t, instance, member, "2.85", http.MethodPut,
		collection+"/"+unattachedID, `{"volumeAttachment":{"volumeId":"`+unattachedID+`"}}`)
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"No volume Block Device Mapping with id "+unattachedID+".", missingStatus, missingHeaders, missing)
	swapStatus, swapHeaders, swapped := computeVersionCall(t, instance, member, "2.85", http.MethodPut, item,
		`{"volumeAttachment":{"volumeId":"`+unattachedID+`"}}`)
	requireNovaPolicyRefusal(t, "os_compute_api:os-volumes-attachments:swap", swapStatus, swapHeaders, swapped)
	olderStatus, olderHeaders, older := update(member, "2.84", "")
	requireNovaPolicyRefusal(t, "os_compute_api:os-volumes-attachments:swap", olderStatus, olderHeaders, older)
	olderFieldStatus, olderFieldHeaders, olderField := update(admin, "2.84", `,"delete_on_termination":true`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute volumeAttachment. Value: {'volumeId': '"+volumeID+
			"', 'delete_on_termination': True}. Additional properties are not allowed "+
			"('delete_on_termination' was unexpected)", olderFieldStatus, olderFieldHeaders, olderField)
	adminSwapStatus, adminSwapHeaders, adminSwap := update(admin, "2.84", "")
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"volume "+volumeID+" is not migrating; this API should only be called by Cinder",
		adminSwapStatus, adminSwapHeaders, adminSwap)

	updateStatus, _, updated := update(member, "2.85",
		`,"delete_on_termination":"yes","device":"/dev/vdb","serverId":"`+serverID+`","id":"`+volumeID+`"`)
	_, _, shown := computeVersionCall(t, instance, member, "2.85", http.MethodGet, item, "")

	require.Equal(t, http.StatusAccepted, updateStatus, "%s", updated)
	assert.Empty(t, updated)
	assert.JSONEq(t, `true`, string(decodeComputeObject(t, shown, "volumeAttachment")["delete_on_termination"]))
	deleteStatus, _, deleted := computeVersionCall(t, instance, member, "2.85", http.MethodDelete,
		"/servers/"+serverID, "")
	require.Equal(t, http.StatusNoContent, deleteStatus, "%s", deleted)
	_, err := volumes.Get(t.Context(), clients.volume, volumeID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
