package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Cinder writes both final statuses without reading what an administrator set
// while the data was being copied.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L726-L762
func TestRestoreOverwritesAStatusResetMeanwhileWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	source := wire.volume(t, `{"volume":{"size":2}}`)
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(source))
	backup := createdResourceID(t, "backup", wire.member(t, http.MethodPost, "/backups",
		`{"backup":{"volume_id":"`+source+`"}}`, http.StatusAccepted))
	control := "/_sandstack/volume/backups/" + backup
	completeVolumeControl(t, wire.f, control+"/complete-create")
	status := func(kind, path string) string {
		var shown map[string]struct {
			Status string `json:"status"`
		}
		require.NoError(t, json.Unmarshal(wire.member(t, http.MethodGet, path, "", http.StatusOK), &shown))
		return shown[kind].Status
	}
	reset := func(path, value string) {
		wire.admin(t, http.MethodPost, path+"/action",
			`{"os-reset_status":{"status":"`+value+`"}}`, http.StatusAccepted)
	}

	for _, restore := range []struct{ volume, backup, outcome, finished string }{
		{"available", "restoring", "/complete-restore", "available"},
		{"error", "restoring", "/complete-restore", "available"},
		{"available", "restoring", "/fail-restore", "error_restoring"},
		{"restoring-backup", "available", "/complete-restore", "available"},
		{"restoring-backup", "error", "/fail-restore", "error_restoring"},
	} {
		var accepted struct {
			Restore struct {
				VolumeID string `json:"volume_id"`
			} `json:"restore"`
		}
		require.NoError(t, json.Unmarshal(wire.member(t, http.MethodPost, "/backups/"+backup+"/restore",
			`{"restore":{}}`, http.StatusAccepted), &accepted))
		target := "/volumes/" + accepted.Restore.VolumeID
		if restore.volume != "restoring-backup" {
			reset(target, restore.volume)
		}
		if restore.backup != "restoring" {
			reset("/backups/"+backup, restore.backup)
		}

		finished, _, data := request(t, wire.f.instance, http.MethodPut, control+restore.outcome, "", adminHeaders)

		assert.Equal(t, http.StatusNoContent, finished, "%+v: %s", restore, data)
		assert.Equal(t, restore.finished, status("volume", target), "%+v", restore)
		assert.Equal(t, "available", status("backup", "/backups/"+backup), "%+v", restore)
	}
}
