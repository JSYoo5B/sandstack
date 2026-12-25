package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3871-L3928
func TestNovaRebuildImagePropertyChecksWire(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	member, _ := primaryComputeToken(t, instance)
	create := `{"server":{"name":"web","flavorRef":"1","imageRef":"` + fixtureImageID + `","networks":"none"}}`
	status, _, body := computeVersionCall(t, instance, member, "2.37", http.MethodPost, "/servers", create)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	action := "/servers/" + createdServerID(t, body) + "/action"
	patch := func(document string) {
		status, _, body := request(t, instance, http.MethodPatch, imagesPath+"/"+fixtureImageID, document,
			map[string]string{"X-Auth-Token": member, "Content-Type": "application/openstack-images-v2.1-json-patch"})
		require.Equal(t, http.StatusOK, status, "%s", body)
	}

	for _, test := range []struct {
		property, value, message string
		status                   int
	}{
		{"hw_architecture", "z80", "Architecture name 'z80' is not recognised", http.StatusBadRequest},
		{"hw_architecture", "riscv64", "Architecture name 'riscv64' is not recognised", http.StatusBadRequest},
		{"hw_architecture", "loongarch64", "Architecture name 'loongarch64' is not recognised",
			http.StatusBadRequest},
		{"img_config_drive", "always", "nova.exception.InvalidImageConfigDrive", http.StatusInternalServerError},
	} {
		patch(`[{"op":"add","path":"/` + test.property + `","value":"` + test.value + `"}]`)

		status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, action,
			`{"rebuild":{"imageRef":"`+fixtureImageID+`"}}`)

		require.Equal(t, test.status, status, "%s", body)
		assert.Contains(t, string(body), test.message)
		patch(`[{"op":"remove","path":"/` + test.property + `"}]`)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L196-L305
func TestNovaServerListReportsLockedValueAfterStatusWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	for _, test := range []struct{ query, message string }{
		{"locked=maybe&status=bogus", "Invalid status value"},
		{"locked=maybe", "Unrecognized value 'maybe'"},
	} {
		status, _, body := computeVersionCall(t, instance, member, "2.73", http.MethodGet, "/servers?"+test.query, "")

		require.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.Contains(t, string(body), test.message)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5229-L5251
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2204-L2213
func TestNovaShelvedAttachmentHasNoDeviceUntilUnshelveWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	clients := newBootClients(t, instance)
	volumeID := createBootableVolume(t, instance, clients.volume)
	call := func(method, path, request string) []byte {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, member, "2.37", method, path, request)
		require.Less(t, status, http.StatusMultipleChoices, "%s", body)
		return body
	}
	body := call(http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+`","networks":"none"}}`)
	server := "/servers/" + createdServerID(t, body)
	call(http.MethodPost, server+"/action", `{"shelve":null}`)

	attached := call(http.MethodPost, server+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+volumeID+`","device":"/dev/vdq"}}`)

	assert.Contains(t, string(attached), `"device":null`)
	assert.NotContains(t, string(call(http.MethodGet, server+"/os-volume_attachments", "")), `"device"`)

	call(http.MethodPost, server+"/action", `{"unshelve":null}`)

	assert.Contains(t, string(call(http.MethodGet, server+"/os-volume_attachments", "")), `"device":"/dev/vdc"`)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L215-L240
func TestNovaBuildingServerHasNoConsoleOutputWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/compute/hold-builds", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = computeVersionCall(t, instance, member, "2.37", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+`","networks":"none"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	status, _, body = computeVersionCall(t, instance, member, "2.1", http.MethodPost,
		"/servers/"+createdServerID(t, body)+"/action", `{"os-getConsoleOutput":{}}`)

	require.Equal(t, http.StatusConflict, status, "%s", body)
	assert.Contains(t, string(body), "is not ready")
}
