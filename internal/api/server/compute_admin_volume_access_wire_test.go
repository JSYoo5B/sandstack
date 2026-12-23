package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1984-L2200
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L598-L619
func TestAdministratorUsesAnotherProjectsVolumesThroughComputeWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	compute := func(token, method, path, body string, want int) map[string]any {
		t.Helper()
		status, _, data := computeVersionCall(t, w.instance, token, "2.67", method, path, body)
		require.Equal(t, want, status, "%s", data)
		decoded := map[string]any{}
		if len(data) > 0 {
			require.NoError(t, json.Unmarshal([]byte(data), &decoded))
		}
		return decoded
	}
	boot := func(token, mapping string, want int) string {
		t.Helper()
		created := compute(token, http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"1","networks":"none","block_device_mapping_v2":[`+mapping+`]}}`,
			want)
		if want != http.StatusAccepted {
			return ""
		}
		id := created["server"].(map[string]any)["id"].(string)
		compute(token, http.MethodGet, "/servers/"+id, "", http.StatusOK)
		compute(token, http.MethodGet, "/servers/"+id, "", http.StatusOK)
		return id
	}
	rootVolume := func(serverID string) string {
		t.Helper()
		listed := compute(w.admin, http.MethodGet, "/servers/"+serverID+"/os-volume_attachments", "",
			http.StatusOK)["volumeAttachments"].([]any)
		require.Len(t, listed, 1)
		return listed[0].(map[string]any)["volumeId"].(string)
	}
	root := w.create(`"size":1,"imageRef":"` + completedFixtureImageID + `"`)
	source := w.create(`"size":1,"imageRef":"` + completedFixtureImageID + `"`)
	snapshot := w.post("/snapshots",
		`{"snapshot":{"volume_id":"`+source+`"}}`)["snapshot"].(map[string]any)["id"].(string)
	fromVolume := `{"source_type":"volume","destination_type":"volume","boot_index":0,"uuid":"`

	owned := boot(w.token, fromVolume+root+`"}`, http.StatusAccepted)
	adminVolume := w.asAdmin(http.MethodPost, "/volumes", `{"volume":{"size":1,"imageRef":"`+
		completedFixtureImageID+`"}}`, http.StatusAccepted)["volume"].(map[string]any)["id"].(string)
	boot(w.token, fromVolume+adminVolume+`"}`, http.StatusBadRequest)

	compute(w.admin, http.MethodPost, "/servers/"+owned+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+adminVolume+`"}}`, http.StatusOK)

	listed := compute(w.token, http.MethodGet, "/servers/"+owned+"/os-volume_attachments", "",
		http.StatusOK)["volumeAttachments"].([]any)
	assert.Len(t, listed, 2)
	compute(w.token, http.MethodDelete, "/servers/"+owned+"/os-volume_attachments/"+adminVolume, "",
		http.StatusNotFound)
	compute(w.admin, http.MethodDelete, "/servers/"+owned+"/os-volume_attachments/"+adminVolume, "",
		http.StatusAccepted)
	released := w.asAdmin(http.MethodGet, "/volumes/"+adminVolume, "", http.StatusOK)["volume"]
	assert.Equal(t, "available", released.(map[string]any)["status"])

	compute(w.admin, http.MethodPost, "/servers/"+owned+"/action",
		`{"createImage":{"name":"kept"}}`, http.StatusAccepted)
	snapshots := w.asAdmin(http.MethodGet, "/snapshots", "", http.StatusOK)["snapshots"].([]any)
	require.Len(t, snapshots, 1)
	assert.Equal(t, "snapshot for kept", snapshots[0].(map[string]any)["name"])

	restored := boot(w.admin, `{"source_type":"snapshot","destination_type":"volume","boot_index":0,`+
		`"uuid":"`+snapshot+`","delete_on_termination":false}`, http.StatusAccepted)
	created := w.asAdmin(http.MethodGet, "/volumes/"+rootVolume(restored), "", http.StatusOK)["volume"]
	assert.Equal(t, snapshot, created.(map[string]any)["snapshot_id"])

	free := w.create(`"size":1,"imageRef":"` + completedFixtureImageID + `"`)
	borrowing := boot(w.admin, fromVolume+free+`","delete_on_termination":true}`, http.StatusAccepted)
	assert.Equal(t, free, rootVolume(borrowing))
	assert.Equal(t, "in-use", w.volume(free)["status"])
	compute(w.admin, http.MethodDelete, "/servers/"+borrowing, "", http.StatusNoContent)
	w.send(w.token, http.MethodGet, w.project+"/volumes/"+free, "", http.StatusNotFound)
}
