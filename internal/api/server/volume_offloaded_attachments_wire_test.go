package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L6461-L6480
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2591-L2664
func TestOffloadedServerAttachmentsDeletedThroughCinderWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	server := computePath + "/servers/" + fixtureServerID
	compute := func(method, path, body string, want int) map[string]any {
		t.Helper()
		status, _, data := request(t, w.instance, method, path, body,
			map[string]string{"X-Auth-Token": w.token, "OpenStack-API-Version": "compute 2.89"})
		require.Equal(t, want, status, "%s", data)
		var decoded map[string]any
		if len(data) > 0 {
			require.NoError(t, json.Unmarshal(data, &decoded))
		}
		return decoded
	}
	shown := func() map[string]any {
		t.Helper()
		return compute(http.MethodGet, server, "", http.StatusOK)["server"].(map[string]any)
	}
	offloaded := w.create(`"size":1`)
	compute(http.MethodPost, server+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+offloaded+`"}}`, http.StatusOK)
	compute(http.MethodPost, server+"/action", `{"shelve":null}`, http.StatusAccepted)
	later := w.create(`"size":1`)
	compute(http.MethodPost, server+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+later+`"}}`, http.StatusOK)

	assert.Equal(t, "reserved", w.volume(offloaded)["status"])
	assert.Equal(t, "in-use", w.volume(later)["status"])
	w.send(w.token, http.MethodPost, w.project+"/volumes/"+offloaded+"/action",
		`{"os-detach":{}}`, http.StatusAccepted)
	listed := w.send(w.token, http.MethodGet, w.project+"/attachments?volume_id="+later, "", http.StatusOK)
	attachment := listed["attachments"].([]any)[0].(map[string]any)["id"].(string)
	w.send(w.token, http.MethodDelete, w.project+"/attachments/"+attachment, "", http.StatusOK)
	assert.Equal(t, "available", w.volume(offloaded)["status"])
	assert.Equal(t, "available", w.volume(later)["status"])
	assert.Len(t, shown()["os-extended-volumes:volumes_attached"], 2)

	compute(http.MethodPost, server+"/action", `{"unshelve":null}`, http.StatusAccepted)
	assert.Equal(t, "SHELVED_OFFLOADED", shown()["status"])
	compute(http.MethodDelete, server+"/os-volume_attachments/"+offloaded, "", http.StatusAccepted)
	compute(http.MethodDelete, server+"/os-volume_attachments/"+later, "", http.StatusAccepted)
	compute(http.MethodPost, server+"/action", `{"unshelve":null}`, http.StatusAccepted)
	assert.Equal(t, "ACTIVE", shown()["status"])
	assert.Empty(t, shown()["os-extended-volumes:volumes_attached"])
}
