package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/assisted_volume_snapshots.py
func TestNovaAssistedVolumeSnapshots(t *testing.T) {
	call := hostAdminCall(t)
	const collection = "/os-assisted-volume-snapshots"
	create := `{"snapshot":{"volume_id":"` + fixtureVolumeID +
		`","create_info":{"snapshot_id":"s","type":"qcow2","new_file":"f"}}}`
	remove := func(info string) string {
		return collection + "/s?" + url.Values{"delete_info": {info}}.Encode()
	}
	attach := func() {
		status, body := call(http.MethodPost, "/servers/"+fixtureServerID+"/os-volume_attachments", "2.1",
			`{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`)
		assert.Equal(t, http.StatusOK, status, "%s", body)
	}
	expect := func(method, path, content string, want int, message string) {
		t.Helper()
		status, body := call(method, path, "2.1", content)

		assert.Equal(t, want, status, "%s %s: %s", method, path, body)
		assert.Contains(t, string(body), message)
	}

	expect(http.MethodPost, collection, create, http.StatusBadRequest, "No volume Block Device Mapping")
	attach()

	expect(http.MethodPost, collection, create, http.StatusOK,
		`{"snapshot":{"id":null,"volumeId":"`+fixtureVolumeID+`"}}`)
	expect(http.MethodPost, collection, `{"snapshot":{"volume_id":"v"}}`, http.StatusBadRequest, "'create_info'")
	expect(http.MethodDelete, remove(`{"volume_id":"`+fixtureVolumeID+`"}`), "", http.StatusNoContent, "")
	expect(http.MethodDelete, collection+"/s", "", http.StatusBadRequest, "'delete_info'")
	expect(http.MethodDelete, remove("x"), "", http.StatusBadRequest, "Expecting value")
	expect(http.MethodDelete, remove(`{}`), "", http.StatusBadRequest, "'volume_id'")
	expect(http.MethodDelete, remove(`[]`), "", http.StatusInternalServerError, "TypeError")
	expect(http.MethodPost, "/servers/"+fixtureServerID+"/action", `{"os-stop":null}`, http.StatusAccepted, "")
	expect(http.MethodDelete, remove(`{"volume_id":"`+fixtureVolumeID+`","merge_target_file":"f"}`), "",
		http.StatusBadRequest, "in vm_state stopped. Cannot do_volume_snapshot_delete")
}

func TestNovaAssistedVolumeSnapshotsRequireServiceOrAdmin(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	member := computeRoleToken(t, instance, projectID, "member")

	status, headers, body := computeCall(t, instance, member, http.MethodDelete,
		"/os-assisted-volume-snapshots/s", "")

	requireNovaPolicyRefusal(t, "os_compute_api:os-assisted-volume-snapshots:delete", status, headers, body)
}
