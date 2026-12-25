package server_test

import (
	"net/http"
	"path"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const connectionInstanceID = "5a1d4c0e-7b1f-4a52-9d0c-6d1f0c6b7e21"

// Cinder looks at the connection info of the attachments, not at their hosts,
// before it connects one more attachment of the same server.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2560-L2580
func TestAttachmentUpdateCountsConnectionInfoWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	reserve := func(volume, connector string) string {
		t.Helper()
		created := w.send(w.token, http.MethodPost, w.project+"/attachments",
			`{"attachment":{"volume_uuid":"`+volume+`","instance_uuid":"`+connectionInstanceID+`"`+connector+`}}`,
			http.StatusOK)
		return created["attachment"].(map[string]any)["id"].(string)
	}
	connect := func(attachment string, want int) map[string]any {
		t.Helper()
		return w.send(w.token, http.MethodPut, w.project+"/attachments/"+attachment,
			`{"attachment":{"connector":{"host":"node-2"}}}`, want)
	}

	t.Run("os-attach with a host", func(t *testing.T) {
		volume := w.create(`"size":1`)
		w.send(w.token, http.MethodPost, w.project+"/volumes/"+volume+"/action",
			`{"os-attach":{"instance_uuid":"`+connectionInstanceID+
				`","host_name":"node-1","mountpoint":"/dev/vdb"}}`, http.StatusAccepted)
		second := reserve(volume, "")

		updated := connect(second, http.StatusOK)

		assert.Equal(t, second, updated["attachment"].(map[string]any)["id"])
	})
	t.Run("connector with a null host", func(t *testing.T) {
		volume := w.create(`"size":1`)
		first := reserve(volume, `,"connector":{"host":null}`)
		w.send(w.token, http.MethodPost, w.project+"/attachments/"+first+"/action",
			`{"os-complete":{}}`, http.StatusNoContent)
		second := reserve(volume, "")

		refused := connect(second, http.StatusConflict)

		assert.Contains(t, refused["conflictingRequest"].(map[string]any)["message"],
			"duplicate connectors detected on volume "+volume)
	})
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1828-L1844
func TestMigrationCompletionKeepsTheNovaHostWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	service := imagePolicyToken(t, w.instance, path.Base(w.project), "service")
	source, replacement := w.create(`"size":1`), w.create(`"size":1`)
	w.volume(source)
	w.volume(replacement)
	sendWithServiceToken(t, w.instance, http.MethodPost, computePath+"/servers/"+fixtureServerID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+source+`"}}`, w.token, "", http.StatusOK)

	sendWithServiceToken(t, w.instance, http.MethodPost, w.adminProject+"/volumes/"+source+"/action",
		`{"os-migrate_volume_completion":{"new_volume":"`+replacement+`"}}`, w.admin, service, http.StatusOK)

	moved := w.send(w.admin, http.MethodGet, w.adminProject+"/volumes/"+replacement, "",
		http.StatusOK)["volume"].(map[string]any)["attachments"].([]any)
	require.Len(t, moved, 1)
	assert.Equal(t, "sandstack", moved[0].(map[string]any)["host_name"])
}
