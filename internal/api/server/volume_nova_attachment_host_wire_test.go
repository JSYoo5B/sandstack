package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Nova connects a volume with a connector that names its compute host, and
// Cinder keeps that host on the attachment. A shelved offloaded server has no
// connector.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/block_device.py#L707-L709
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L1976-L1985
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/views/volumes.py#L123-L129
func TestNovaAttachmentNamesTheComputeHostWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	server := computePath + "/servers/" + fixtureServerID
	compute := func(token, method, path, body string, want int) map[string]any {
		t.Helper()
		status, _, data := request(t, w.instance, method, path, body,
			map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "compute 2.89"})
		require.Equal(t, want, status, "%s", data)
		var decoded map[string]any
		if len(data) > 0 {
			require.NoError(t, json.Unmarshal(data, &decoded))
		}
		return decoded
	}
	attachments := func(volume string) []any {
		t.Helper()
		return w.send(w.admin, http.MethodGet, w.adminProject+"/volumes/"+volume, "",
			http.StatusOK)["volume"].(map[string]any)["attachments"].([]any)
	}
	listed := func(host string) []any {
		t.Helper()
		return w.send(w.admin, http.MethodGet, w.adminProject+"/attachments?all_tenants=1&attached_host="+host, "",
			http.StatusOK)["attachments"].([]any)
	}
	host := compute(w.admin, http.MethodGet, server, "",
		http.StatusOK)["server"].(map[string]any)["OS-EXT-SRV-ATTR:host"]
	require.Equal(t, "sandstack", host)
	connected := w.create(`"size":1`)
	compute(w.token, http.MethodPost, server+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+connected+`"}}`, http.StatusOK)

	require.Len(t, attachments(connected), 1)
	assert.Equal(t, host, attachments(connected)[0].(map[string]any)["host_name"])
	assert.Nil(t, w.volume(connected)["attachments"].([]any)[0].(map[string]any)["host_name"])
	assert.Len(t, listed("sandstack"), 1)
	assert.Empty(t, listed("elsewhere"))

	w.send(w.token, http.MethodPost, w.project+"/volumes/"+connected+"/action",
		`{"os-attach":{"host_name":"sandstack","mountpoint":"/dev/vdz"}}`, http.StatusAccepted)
	require.Len(t, attachments(connected), 1)
	assert.Equal(t, "/dev/vdb", attachments(connected)[0].(map[string]any)["device"])

	compute(w.token, http.MethodPost, server+"/action", `{"shelve":null}`, http.StatusAccepted)
	unconnected := w.create(`"size":1`)
	compute(w.token, http.MethodPost, server+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+unconnected+`"}}`, http.StatusOK)

	require.Len(t, attachments(unconnected), 1)
	assert.Nil(t, attachments(unconnected)[0].(map[string]any)["host_name"])
	assert.Empty(t, listed("sandstack"))
}
