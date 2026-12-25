package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type statusRefusal struct {
	name, method, path, body string
	allowed                  []string
	message                  func(status string) string
}

func volumeStatusRefusals(id, backup string) []statusRefusal {
	always := func(message string) func(string) string { return func(string) string { return message } }
	action := "/volumes/" + id + "/action"
	return []statusRefusal{
		{"delete", http.MethodDelete, "/volumes/" + id, "",
			[]string{"available", "error", "error_restoring", "error_extending", "error_managing"},
			always("Invalid volume: Volume status must be available or error or error_restoring or error_extending or " +
				"error_managing and must not be migrating, attached, belong to a group, have snapshots, awaiting a " +
				"transfer, or be disassociated from snapshots after volume transfer.")},
		{"extend", http.MethodPost, action, `{"os-extend":{"new_size":2}}`, []string{"available", "in-use"},
			func(status string) string {
				return "Invalid volume: Volume " + id + " status must be '{'status': 'available'}' to extend, currently " +
					status + "."
			}},
		{"snapshot", http.MethodPost, "/snapshots", `{"snapshot":{"volume_id":"` + id + `"}}`, []string{"available"},
			func(status string) string {
				switch status {
				case "maintenance":
					return "Invalid volume: The snapshot cannot be created when the volume is in maintenance mode."
				case "error":
					return "Invalid volume: The snapshot cannot be created when the volume is in error status."
				}
				return "Invalid volume: Volume " + id + " status must be available, but current status is: " + status + "."
			}},
		{"backup", http.MethodPost, "/backups", `{"backup":{"volume_id":"` + id + `"}}`, []string{"available"},
			func(status string) string {
				return `Invalid volume: Volume to be backed up must be available or in-use, but the current status is "` +
					status + `".`
			}},
		{"restore", http.MethodPost, "/backups/" + backup + "/restore", `{"restore":{"volume_id":"` + id + `"}}`,
			[]string{"available"}, always("Invalid volume: Volume to be restored to must be available")},
		{"retype", http.MethodPost, action, `{"os-retype":{"new_type":"other"}}`, []string{"available", "in-use"},
			always("Invalid volume: Retype needs volume to be in available or in-use state, not be part of an active " +
				"migration or a consistency group, requested type has to be different that the one from the volume, and " +
				"for in-use volumes front-end qos specs cannot change.")},
		{"upload", http.MethodPost, action, `{"os-volume_upload_image":{"image_name":"copy","force":true}}`,
			[]string{"available"}, always("Invalid volume: Volume " + id + " status must be available")},
		{"transfer", http.MethodPost, "/volume-transfers", `{"transfer":{"volume_id":"` + id + `"}}`,
			[]string{"available"}, always("Invalid volume: status must be available")},
		{"attachment", http.MethodPost, "/attachments", `{"attachment":{"volume_uuid":"` + id + `"}}`,
			[]string{"available", "downloading"}, func(status string) string {
				if strings.Contains(status, "error") {
					return "Invalid volume: Volume attachments can not be created if the volume is in an error state. " +
						"The Volume " + id + " currently has a status of: " + status + " "
				}
				return "Invalid volume: Volume " + id + " status must be available or downloading to reserve, " +
					"but the current status is " + status + "."
			}},
		{"readonly", http.MethodPost, action, `{"os-update_readonly_flag":{"readonly":true}}`, []string{"available"},
			func(status string) string {
				return "Invalid volume: Volume " + id + " status must be available to update readonly flag, " +
					"but current status is: " + status + "."
			}},
		{"copy", http.MethodPost, "/volumes", `{"volume":{"size":1,"source_volid":"` + id + `"}}`,
			[]string{"available", "in-use"},
			always("Invalid volume: Originating source volume status must be one of 'available, in-use' values")},
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L475-L518
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L983-L1140
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1483-L1615
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1865-L1982
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/api.py#L218-L450
func TestVolumeStatusRefusalsChangeNothingWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	wire.admin(t, http.MethodPost, "/types", `{"volume_type":{"name":"other"}}`, http.StatusOK)
	id := wire.volume(t, `{"volume":{"size":1}}`)
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(id))
	backup := createdResourceID(t, "backup", wire.member(t, http.MethodPost, "/backups",
		`{"backup":{"volume_id":"`+id+`"}}`, http.StatusAccepted))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/backups/"+backup+"/complete-create")

	for _, status := range []string{
		"creating", "reserved", "attaching", "detaching", "maintenance", "error", "error_deleting",
		"error_extending", "error_restoring", "error_managing", "uploading", "backing-up", "restoring-backup",
		"retyping", "extending", "awaiting-transfer", "downloading",
	} {
		wire.admin(t, http.MethodPost, "/volumes/"+id+"/action",
			fmt.Sprintf(`{"os-reset_status":{"status":%q}}`, status), http.StatusAccepted)
		before := wire.member(t, http.MethodGet, "/volumes/"+id, "", http.StatusOK)
		usage := wire.admin(t, http.MethodGet, "/os-quota-sets/"+wire.f.project+"?usage=true", "", http.StatusOK)

		for _, refusal := range volumeStatusRefusals(id, backup) {
			if slices.Contains(refusal.allowed, status) {
				continue
			}
			t.Run(status+" "+refusal.name, func(t *testing.T) {
				refused := wire.member(t, refusal.method, refusal.path, refusal.body, http.StatusBadRequest)
				after := wire.member(t, http.MethodGet, "/volumes/"+id, "", http.StatusOK)
				usageAfter := wire.admin(t, http.MethodGet,
					"/os-quota-sets/"+wire.f.project+"?usage=true", "", http.StatusOK)

				assert.JSONEq(t, cinderBadRequest(refusal.message(status)), string(refused))
				assert.JSONEq(t, string(before), string(after))
				assert.JSONEq(t, string(usage), string(usageAfter))
			})
		}
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2108-L2148
func TestDeletedVolumeLeavesNoTransferWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	transferID, authKey := offerFixtureVolume(t, f)
	resetFixtureVolumeStatus(t, f, "available")
	owner := volumePath + "/" + f.project
	status, _, data := request(t, f.instance, http.MethodDelete, owner+"/volumes/"+fixtureVolumeID, "", f.owner)
	require.Equal(t, http.StatusAccepted, status, "%s", data)

	listed := f.send(t, http.MethodGet, owner+"/os-volume-transfer", "", f.owner, http.StatusOK)

	assert.JSONEq(t, `{"transfers":[]}`, string(listed))
	f.send(t, http.MethodGet, owner+"/os-volume-transfer/"+transferID, "", f.owner, http.StatusNotFound)
	f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/os-volume-transfer/"+transferID+"/accept",
		`{"accept":{"auth_key":"`+authKey+`"}}`, f.admin, http.StatusNotFound)
}

// Only an attachment that was completed keeps the volume.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L475-L481
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L1934-L1941
func TestReservationDoesNotKeepADeletableVolumeWire(t *testing.T) {
	for _, completed := range []bool{false, true} {
		t.Run(fmt.Sprintf("completed %t", completed), func(t *testing.T) {
			wire := genericGroupWire{newVolumePolicyWireFixture(t)}
			volume := wire.volume(t, `{"volume":{"size":1}}`)
			path := "/volumes/" + volume
			completeVolumeControl(t, wire.f, volumeCompleteCreatePath(volume))
			attachment := createdResourceID(t, "attachment", wire.member(t, http.MethodPost, "/attachments",
				`{"attachment":{"volume_uuid":"`+volume+`"}}`, http.StatusOK))
			if completed {
				status, _, data := request(t, wire.f.instance, http.MethodPost,
					volumePath+"/"+wire.f.project+"/attachments/"+attachment+"/action", `{"os-complete":{}}`,
					map[string]string{"X-Auth-Token": wire.f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.64"})
				require.Equal(t, http.StatusNoContent, status, "%s", data)
			}
			wire.member(t, http.MethodDelete, path, "", http.StatusBadRequest)
			wire.admin(t, http.MethodPost, path+"/action", `{"os-reset_status":{"status":"available"}}`,
				http.StatusAccepted)

			if completed {
				wire.member(t, http.MethodDelete, path, "", http.StatusBadRequest)
				wire.member(t, http.MethodGet, "/attachments/"+attachment, "", http.StatusOK)
				return
			}
			wire.member(t, http.MethodDelete, path, "", http.StatusAccepted)

			wire.member(t, http.MethodGet, "/attachments/"+attachment, "", http.StatusNotFound)
			assert.Zero(t, gigabytesInUse(t, wire, "volumes___DEFAULT__"))
		})
	}
}

// Cinder reads the volume again before it finishes a backup, so a backup whose
// volume is gone never becomes available.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L488-L605
func TestBackupOfAVolumeDeletedMeanwhileWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	volume := wire.volume(t, `{"volume":{"size":2}}`)
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(volume))
	backup := createdResourceID(t, "backup", wire.member(t, http.MethodPost, "/backups",
		`{"backup":{"volume_id":"`+volume+`"}}`, http.StatusAccepted))
	show := func() (string, int) {
		var shown struct {
			Backup struct {
				Status string `json:"status"`
				Size   int    `json:"size"`
			} `json:"backup"`
		}
		require.NoError(t, json.Unmarshal(
			wire.member(t, http.MethodGet, "/backups/"+backup, "", http.StatusOK), &shown))
		return shown.Backup.Status, shown.Backup.Size
	}
	wire.admin(t, http.MethodPost, "/volumes/"+volume+"/action", `{"os-force_delete":{}}`, http.StatusAccepted)

	finished, _, data := request(t, wire.f.instance, http.MethodPut,
		"/_sandstack/volume/backups/"+backup+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	status, size := show()

	assert.Equal(t, http.StatusConflict, finished, "%s", data)
	assert.Equal(t, "creating", status)
	assert.Equal(t, 2, size)

	completeVolumeControl(t, wire.f, "/_sandstack/volume/backups/"+backup+"/fail-create")
	status, size = show()

	assert.Equal(t, "error", status)
	assert.Equal(t, 2, size)
}
