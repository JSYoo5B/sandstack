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

// Every accepted restore runs to its end, also when a status reset let another
// one of the same backup start.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/api.py#L371-L451
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L726-L762
func TestOverlappingRestoresOfABackupAllFinishWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	source := wire.volume(t, `{"volume":{"size":2}}`)
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(source))
	backup := createdResourceID(t, "backup", wire.member(t, http.MethodPost, "/backups",
		`{"backup":{"volume_id":"`+source+`"}}`, http.StatusAccepted))
	control := "/_sandstack/volume/backups/" + backup
	completeVolumeControl(t, wire.f, control+"/complete-create")
	status := func(id string) string {
		var shown struct {
			Volume struct {
				Status string `json:"status"`
			} `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(wire.member(t, http.MethodGet, "/volumes/"+id, "", http.StatusOK), &shown))
		return shown.Volume.Status
	}
	var targets []string
	for range 3 {
		var accepted struct {
			Restore struct {
				VolumeID string `json:"volume_id"`
			} `json:"restore"`
		}
		require.NoError(t, json.Unmarshal(wire.member(t, http.MethodPost, "/backups/"+backup+"/restore",
			`{"restore":{}}`, http.StatusAccepted), &accepted))
		targets = append(targets, accepted.Restore.VolumeID)
		wire.admin(t, http.MethodPost, "/backups/"+backup+"/action",
			`{"os-reset_status":{"status":"available"}}`, http.StatusAccepted)
	}
	wire.admin(t, http.MethodPost, "/volumes/"+targets[1]+"/action", `{"os-force_delete":{}}`, http.StatusAccepted)

	completeVolumeControl(t, wire.f, control+"/fail-restore")
	first, waiting := status(targets[0]), status(targets[2])
	completeVolumeControl(t, wire.f, control+"/complete-restore")
	last := status(targets[2])
	again, _, _ := request(t, wire.f.instance, http.MethodPut, control+"/complete-restore", "", adminHeaders)

	assert.Equal(t, "error_restoring", first)
	assert.Equal(t, "restoring-backup", waiting)
	assert.Equal(t, "available", last)
	assert.Equal(t, http.StatusConflict, again)
}

// The restore is what makes a volume created from a backup available.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/manager/create_volume.py#L1186-L1208
func TestCompletingAVolumeFromABackupFinishesTheRestoreWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	source := wire.volume(t, `{"volume":{"size":2,"name":"original"}}`)
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(source))
	backup := createdResourceID(t, "backup", wire.member(t, http.MethodPost, "/backups",
		`{"backup":{"volume_id":"`+source+`"}}`, http.StatusAccepted))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/backups/"+backup+"/complete-create")
	restored := wire.volume(t, `{"volume":{"backup_id":"`+backup+`"}}`)

	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(restored))

	shownBackup := wire.member(t, http.MethodGet, "/backups/"+backup, "", http.StatusOK)
	shownVolume := wire.member(t, http.MethodGet, "/volumes/"+restored, "", http.StatusOK)
	assert.Contains(t, string(shownBackup), `"status":"available"`)
	assert.Contains(t, string(shownVolume), `"status":"available"`)
	assert.Contains(t, string(shownVolume), `"src_backup_id":"`+backup+`"`)
	finished, _, _ := request(t, wire.f.instance, http.MethodPut,
		"/_sandstack/volume/backups/"+backup+"/complete-restore", "", adminHeaders)
	assert.Equal(t, http.StatusConflict, finished)
}
