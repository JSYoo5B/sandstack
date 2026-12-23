package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type wireUserMessage struct {
	RequestID    string `json:"request_id"`
	ResourceType string `json:"resource_type"`
	ResourceUUID string `json:"resource_uuid"`
	EventID      string `json:"event_id"`
	UserMessage  string `json:"user_message"`
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1261-L1275
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L3018-L3024
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/manager.py#L366-L376
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/manager.py#L645-L656
func TestCinderFailureUserMessagesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owner := map[string]string{
		"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.64",
	}
	base := volumePath + "/" + f.project
	want := []wireUserMessage{}
	accept := func(path, body, resourceType, resourceUUID, event, message string) string {
		status, headers, data := request(t, f.instance, http.MethodPost, base+path, body, owner)
		require.Equal(t, http.StatusAccepted, status, "%s", data)
		if resourceUUID == "" {
			var created map[string]struct {
				ID string `json:"id"`
			}
			require.NoError(t, json.Unmarshal(data, &created))
			for _, resource := range created {
				resourceUUID = resource.ID
			}
		}
		if event != "" {
			want = append(want, wireUserMessage{
				RequestID: headers.Get("X-Openstack-Request-Id"), ResourceType: resourceType,
				ResourceUUID: resourceUUID, EventID: event, UserMessage: message,
			})
		}
		return resourceUUID
	}
	createSnapshot := fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, fixtureVolumeID)
	createBackup := fmt.Sprintf(`{"backup":{"volume_id":%q}}`, fixtureVolumeID)

	snapshot := accept("/snapshots", createSnapshot, "VOLUME_SNAPSHOT", "",
		"VOLUME_VOLUME_SNAPSHOT_009_013", "create snapshot:Snapshot failed to create.")
	completeVolumeControl(t, f, snapshotControlPath(snapshot, "fail-create"))
	failed := accept("/backups", createBackup, "VOLUME_BACKUP", "",
		"VOLUME_VOLUME_BACKUP_013_020", "create backup:Backup driver failed to create backup.")
	completeVolumeControl(t, f, backupControlPath(failed, "fail-create"))
	backup := accept("/backups", createBackup, "", "", "", "")
	completeVolumeControl(t, f, backupControlPath(backup, "complete-create"))
	accept("/backups/"+backup+"/restore", `{"restore":{}}`, "VOLUME_BACKUP", backup,
		"VOLUME_VOLUME_BACKUP_015_026", "restore backup:Backup driver failed to restore backup.")
	completeVolumeControl(t, f, backupControlPath(backup, "fail-restore"))
	accept("/volumes/"+fixtureVolumeID+"/action", `{"os-extend":{"new_size":11}}`, "VOLUME", fixtureVolumeID,
		"VOLUME_VOLUME_007_010", "extend volume:Volume Driver failed to extend volume.")
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+fixtureVolumeID+"/fail-extend")

	data := f.send(t, http.MethodGet, base+"/messages", "", owner, http.StatusOK)

	var listed struct {
		Messages []wireUserMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(data, &listed))
	assert.ElementsMatch(t, want, listed.Messages)
}
