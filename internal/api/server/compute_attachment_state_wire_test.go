package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stateRefusalBody(serverID, method, state string) string {
	return `{"conflictingRequest":{"code":409,"message":"Cannot '` + method + `' instance ` + serverID +
		` while it is in ` + state + `"}}`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5349-L5457
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L390-L420
func TestComputeAttachmentTaskAndShelvedStateWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	collection := "/servers/" + fixtureServerID + "/os-volume_attachments"
	attach := `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `"}}`
	call := func(token, version, method, path, body string) (int, []byte) {
		t.Helper()
		status, _, response := computeVersionCall(t, instance, token, version, method, path, body)
		return status, response
	}
	accept := func(token, path, body string) {
		t.Helper()
		status, response := call(token, "2.1", http.MethodPost, path, body)
		require.Less(t, status, http.StatusMultipleChoices, "%s", response)
	}
	action := "/servers/" + fixtureServerID + "/action"
	accept(member, collection, attach)
	accept(admin, action, `{"shelve":null}`)

	oldStatus, old := call(member, "2.19", http.MethodDelete, collection+"/"+fixtureVolumeID, "")
	accept(admin, action, `{"os-resetState":{"state":"active"}}`)
	call(member, "2.1", http.MethodPost, action, `{"changePassword":{"adminPass":"fixture"}}`)
	attachStatus, attached := call(member, "2.1", http.MethodPost, collection, attach)
	detachStatus, detached := call(member, "2.1", http.MethodDelete, collection+"/"+fixtureVolumeID, "")

	require.Equal(t, http.StatusConflict, oldStatus, "%s", old)
	assert.JSONEq(t, stateRefusalBody(fixtureServerID, "detach_volume", "vm_state shelved_offloaded"), string(old))
	require.Equal(t, http.StatusConflict, attachStatus, "%s", attached)
	assert.JSONEq(t, stateRefusalBody(fixtureServerID, "attach_volume", "task_state updating_password"),
		string(attached))
	require.Equal(t, http.StatusConflict, detachStatus, "%s", detached)
	assert.JSONEq(t, stateRefusalBody(fixtureServerID, "detach_volume", "task_state updating_password"),
		string(detached))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5507-L5523
func TestComputeSwapVolumeChecksServerStateWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	collection := "/servers/" + fixtureServerID + "/os-volume_attachments"
	status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, collection,
		`{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost,
		volumePath+"/"+projectID+"/volumes/"+fixtureVolumeID+"/action",
		`{"os-reset_status":{"migration_status":"migrating"}}`, map[string]string{"X-Auth-Token": admin})
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = computeVersionCall(t, instance, member, "2.1", http.MethodPost,
		"/servers/"+fixtureServerID+"/action", `{"os-stop":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	status, _, body = computeVersionCall(t, instance, admin, "2.1", http.MethodPut, collection+"/"+fixtureVolumeID,
		`{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`)

	require.Equal(t, http.StatusConflict, status, "%s", body)
	assert.JSONEq(t, stateRefusalBody(fixtureServerID, "swap_volume", "vm_state stopped"), string(body))
}
