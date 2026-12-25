package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Cinder updates the target volume before the backup, so a restore whose
// target is gone never makes the backup available again.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L726-L762
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L3235-L3260
func TestRestoreToAVolumeDeletedMeanwhileWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	volume := wire.volume(t, `{"volume":{"size":2}}`)
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(volume))
	backup := createdResourceID(t, "backup", wire.member(t, http.MethodPost, "/backups",
		`{"backup":{"volume_id":"`+volume+`"}}`, http.StatusAccepted))
	control := "/_sandstack/volume/backups/" + backup
	completeVolumeControl(t, wire.f, control+"/complete-create")
	status := func() string {
		var shown struct {
			Backup struct {
				Status string `json:"status"`
			} `json:"backup"`
		}
		require.NoError(t, json.Unmarshal(
			wire.member(t, http.MethodGet, "/backups/"+backup, "", http.StatusOK), &shown))
		return shown.Backup.Status
	}
	wire.member(t, http.MethodPost, "/backups/"+backup+"/restore",
		`{"restore":{"volume_id":"`+volume+`"}}`, http.StatusAccepted)
	wire.admin(t, http.MethodPost, "/volumes/"+volume+"/action", `{"os-force_delete":{}}`, http.StatusAccepted)

	for _, outcome := range []string{"/complete-restore", "/fail-restore"} {
		finished, _, data := request(t, wire.f.instance, http.MethodPut, control+outcome, "", adminHeaders)

		assert.Equal(t, http.StatusConflict, finished, "%s: %s", outcome, data)
		assert.Equal(t, "restoring", status(), outcome)
	}

	wire.admin(t, http.MethodPost, "/backups/"+backup+"/action", `{"os-reset_status":{"status":"available"}}`,
		http.StatusAccepted)
	assert.Equal(t, "available", status())
}
