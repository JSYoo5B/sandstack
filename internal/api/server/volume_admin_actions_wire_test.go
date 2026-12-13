package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	volumeStatusList = "('creating', 'available', 'deleting', 'error', 'error_deleting', 'error_managing', " +
		"'managing', 'attaching', 'in-use', 'detaching', 'maintenance', 'restoring-backup', 'error_restoring', " +
		"'reserved', 'awaiting-transfer', 'backing-up', 'error_backing-up', 'error_extending', 'downloading', " +
		"'uploading', 'retyping', 'extending')"
	snapshotStatusList = "('error', 'available', 'creating', 'deleting', 'deleted', 'updating', 'error_deleting', " +
		"'unmanaging', 'backing-up', 'restoring')"
	forceDeleteConflict = "Invalid volume: Volume  must not be migrating, attached, belong to a group, have " +
		"snapshots, awaiting a transfer, or be disassociated from snapshots after volume transfer."
)

func createdID(t *testing.T, data []byte, key string) string {
	t.Helper()
	var created map[string]struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	require.NotEmpty(t, created[key].ID)
	return created[key].ID
}

func ownerSnapshot(t *testing.T, f volumePolicyWireFixture) string {
	t.Helper()
	data := f.send(t, http.MethodPost, volumePath+"/"+f.project+"/snapshots",
		fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, fixtureVolumeID), f.owner, http.StatusAccepted)
	id := createdID(t, data, "snapshot")
	completeVolumeControl(t, f, snapshotControlPath(id, "complete-create"))
	return id
}

func ownerBackup(t *testing.T, f volumePolicyWireFixture, body string) string {
	t.Helper()
	data := f.send(t, http.MethodPost, volumePath+"/"+f.project+"/backups", body, f.owner, http.StatusAccepted)
	id := createdID(t, data, "backup")
	completeVolumeControl(t, f, backupControlPath(id, "complete-create"))
	return id
}

func fullBackupBody() string {
	return fmt.Sprintf(`{"backup":{"volume_id":%q}}`, fixtureVolumeID)
}

func overLimitBody(message string) string {
	return fmt.Sprintf(`{"overLimit":{"code":413,"message":%q,"retryAfter":"0"}}`, message)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L38-L344
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volume_actions.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/snapshot_actions.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/backup_actions.py
func TestVolumeAdminActionsRefuseMembersWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.project
	snapshot := ownerSnapshot(t, f)
	backup := ownerBackup(t, f, fullBackupBody())
	volumeAction := projectPath + "/volumes/" + fixtureVolumeID + "/action"
	snapshotAction := projectPath + "/snapshots/" + snapshot + "/action"
	backupAction := projectPath + "/backups/" + backup + "/action"

	for _, test := range []struct {
		name, path, body, rule string
	}{
		{"reset volume", volumeAction, `{"os-reset_status":{"status":"error"}}`,
			"volume_extension:volume_admin_actions:reset_status"},
		{"force delete volume", volumeAction, `{"os-force_delete":{}}`,
			"volume_extension:volume_admin_actions:force_delete"},
		{"force detach volume", volumeAction, `{"os-force_detach":{}}`,
			"volume_extension:volume_admin_actions:force_detach"},
		{"reset snapshot", snapshotAction, `{"os-reset_status":{"status":"error"}}`,
			"volume_extension:snapshot_admin_actions:reset_status"},
		{"force delete snapshot", snapshotAction, `{"os-force_delete":{}}`,
			"volume_extension:snapshot_admin_actions:force_delete"},
		{"reset backup", backupAction, `{"os-reset_status":{"status":"error"}}`,
			"volume_extension:backup_admin_actions:reset_status"},
		{"force delete backup", backupAction, `{"os-force_delete":{}}`,
			"volume_extension:backup_admin_actions:force_delete"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodPost, test.path, test.body, f.owner, http.StatusForbidden)

			assertCinderPolicyRefusal(t, body, test.rule)
		})
	}

	invalid := f.send(t, http.MethodPost, volumeAction, `{"os-reset_status":{}}`, f.owner, http.StatusBadRequest)
	foreign := f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/snapshots/"+snapshot+"/action",
		`{"os-force_delete":{}}`, f.admin, http.StatusAccepted)
	missing := f.send(t, http.MethodPost, snapshotAction, `{"os-force_delete":{}}`, f.owner, http.StatusNotFound)
	shown := f.send(t, http.MethodGet, projectPath+"/volumes/"+fixtureVolumeID, "", f.owner, http.StatusOK)

	assert.JSONEq(t, cinderBadRequest("Must specify 'status', 'attach_status' or 'migration_status' for update."),
		string(invalid))
	assert.Empty(t, foreign)
	assert.JSONEq(t, faultBody("itemNotFound", 404, "Snapshot "+snapshot+" could not be found."), string(missing))
	assert.Contains(t, string(shown), `"status":"available"`)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/admin_actions.py#L24-L169
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/validators.py#L320-L395
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/objects/fields.py#L113-L196
func TestVolumeAdminActionSchemasWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminPath := volumePath + "/" + f.adminProject
	backup := ownerBackup(t, f, fullBackupBody())
	volumeAction := adminPath + "/volumes/" + fixtureVolumeID + "/action"
	snapshotAction := adminPath + "/snapshots/" + fixtureVolumeID + "/action"
	backupAction := adminPath + "/backups/" + backup + "/action"

	for _, test := range []struct {
		name, path, body, message string
	}{
		{"empty volume reset", volumeAction, `{"os-reset_status":{"status":"","attach_status":null}}`,
			"Must specify 'status', 'attach_status' or 'migration_status' for update."},
		{"volume status", volumeAction, `{"os-reset_status":{"status":"Bogus"}}`,
			"Volume status: Bogus is invalid, valid statuses are: " + volumeStatusList + "."},
		{"attach status", volumeAction, `{"os-reset_status":{"attach_status":"attaching"}}`,
			"Volume attach status: attaching is invalid, valid statuses are: ['attached', 'detached']."},
		{"migration status", volumeAction, `{"os-reset_status":{"migration_status":"moving"}}`,
			"Volume migration status: moving is invalid, valid statuses are: ('migrating', 'error', 'success', " +
				"'completing', 'none', 'starting')."},
		{"status type", volumeAction, `{"os-reset_status":{"status":1}}`,
			"Invalid input for field/attribute status. Value: 1. 1 is not of type 'string', 'null'"},
		{"volume extra field", volumeAction, `{"os-reset_status":{"status":"error","host":"h"}}`,
			"Invalid input for field/attribute os-reset_status. Value: {'status': 'error', 'host': 'h'}. " +
				"Additional properties are not allowed ('host' was unexpected)"},
		{"force detach null", volumeAction, `{"os-force_detach":null}`,
			"Invalid input for field/attribute os-force_detach. Value: None. None is not of type 'object'"},
		{"force detach field", volumeAction, `{"os-force_detach":{"attachment_id":1}}`,
			"Invalid input for field/attribute attachment_id. Value: 1. 1 is not of type 'string', 'null'"},
		{"snapshot status", snapshotAction, `{"os-reset_status":{"status":""}}`,
			"Snapshot status:  is invalid, valid statuses are: " + snapshotStatusList + "."},
		{"backup status", backupAction, `{"os-reset_status":{"status":"creating"}}`,
			"Backup status: creating is invalid, valid statuses are: ['available', 'error']."},
		{"backup missing status", backupAction, `{"os-reset_status":{}}`,
			"Invalid input for field/attribute os-reset_status. Value: {}. 'status' is a required property"},
		{"backup unknown action", backupAction, `{"os-unknown":{}}`,
			"There is no such action: os-unknown. Verify the request body and Content-Type header and try again."},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodPost, test.path, test.body, f.admin, http.StatusBadRequest)

			assert.JSONEq(t, cinderBadRequest(test.message), string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L56-L224
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L417-L519
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2591-L2663
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/middleware/fault.py#L45-L79
func TestVolumeAdminActionOutcomesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminPath := volumePath + "/" + f.adminProject
	ownerVolume := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	action := adminPath + "/volumes/" + fixtureVolumeID + "/action"
	snapshot := ownerSnapshot(t, f)
	full := ownerBackup(t, f, fullBackupBody())
	ownerBackup(t, f, fmt.Sprintf(`{"backup":{"volume_id":%q,"incremental":true}}`, fixtureVolumeID))

	deleting := f.send(t, http.MethodPost, action, `{"os-reset_status":{"status":"deleting"}}`, f.admin,
		http.StatusBadRequest)
	inUse := f.send(t, http.MethodPost, action, `{"os-reset_status":{"status":"IN-USE"}}`, f.admin,
		http.StatusBadRequest)
	status, headers, reset := request(t, f.instance, http.MethodPost, action,
		`{"os-reset_status":{"status":"Error_Deleting"}}`, f.admin)
	resetVolume := f.send(t, http.MethodGet, ownerVolume, "", f.owner, http.StatusOK)
	withSnapshots := f.send(t, http.MethodPost, action, `{"os-force_delete":null}`, f.admin, http.StatusBadRequest)
	unknownAttachment := f.send(t, http.MethodPost, action,
		fmt.Sprintf(`{"os-force_detach":{"attachment_id":%q,"connector":{"host":"h"}}}`, snapshot), f.admin,
		http.StatusConflict)
	foreignParent := f.send(t, http.MethodPost, adminPath+"/backups/"+full+"/action", `{"os-force_delete":{}}`,
		f.admin, http.StatusAccepted)
	missing := f.send(t, http.MethodPost, adminPath+"/volumes/"+snapshot+"/action", `{"os-force_delete":{}}`,
		f.admin, http.StatusNotFound)

	assert.JSONEq(t, cinderBadRequest("Cannot reset-state to deleting"), string(deleting))
	assert.JSONEq(t, cinderBadRequest("Cannot reset-state to in-use because volume does not have any attachments."),
		string(inUse))
	assert.Equal(t, http.StatusAccepted, status)
	assert.Equal(t, "application/json", headers.Get("Content-Type"))
	assert.Empty(t, reset)
	assert.Contains(t, string(resetVolume), `"status":"error_deleting"`)
	assert.JSONEq(t, cinderBadRequest(forceDeleteConflict), string(withSnapshots))
	assert.JSONEq(t, faultBody("conflictingRequest", 409,
		"ConflictNovaUsingAttachment: Detach volume from instance  using the Compute API"), string(unknownAttachment))
	assert.Empty(t, foreignParent)
	assert.JSONEq(t, faultBody("itemNotFound", 404, "Volume "+snapshot+" could not be found."), string(missing))

	forced := map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.23"}
	status, headers, deleted := request(t, f.instance, http.MethodDelete,
		adminPath+"/volumes/"+fixtureVolumeID+"?force=true&cascade=true", "", forced)
	gone := f.send(t, http.MethodGet, ownerVolume, "", f.owner, http.StatusNotFound)

	assert.Equal(t, http.StatusAccepted, status, "%s", deleted)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))
	assert.JSONEq(t, faultBody("itemNotFound", 404, "Volume "+fixtureVolumeID+" could not be found."), string(gone))
	f.send(t, http.MethodGet, volumePath+"/"+f.project+"/snapshots/"+snapshot, "", f.owner, http.StatusNotFound)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1554-L1663
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1883-L2004
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_transfer.py#L112-L135
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L206-L237
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/openstack/wsgi.py#L1310-L1344
func TestVolumeQuotaPathsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.project
	adminPath := volumePath + "/" + f.adminProject
	ownerVolume := projectPath + "/volumes/" + fixtureVolumeID
	memberQuota := adminPath + "/os-quota-sets/" + f.project
	createWireVolumeType(t, f, `{"volume_type":{"name":"gold"}}`)
	backup := ownerBackup(t, f, fullBackupBody())
	f.send(t, http.MethodPut, memberQuota,
		`{"quota_set":{"gigabytes":1,"volumes":1,"volumes_gold":0}}`, f.admin, http.StatusOK)

	extend := f.send(t, http.MethodPost, ownerVolume+"/action", `{"os-extend":{"new_size":2}}`, f.owner,
		http.StatusRequestEntityTooLarge)
	retype := f.send(t, http.MethodPost, ownerVolume+"/action", `{"os-retype":{"new_type":"gold"}}`, f.owner,
		http.StatusRequestEntityTooLarge)
	restore := f.send(t, http.MethodPost, projectPath+"/backups/"+backup+"/restore", `{"restore":{}}`, f.owner,
		http.StatusRequestEntityTooLarge)
	unchanged := f.send(t, http.MethodGet, ownerVolume, "", f.owner, http.StatusOK)
	backupAfter := f.send(t, http.MethodGet, projectPath+"/backups/"+backup, "", f.owner, http.StatusOK)

	assert.JSONEq(t, overLimitBody("VolumeSizeExceedsAvailableQuota: Requested volume or snapshot exceeds allowed "+
		"gigabytes quota. Requested 1G, quota is 1G and 1G has been consumed."), string(extend))
	assert.JSONEq(t, overLimitBody("VolumeLimitExceeded: Maximum number of volumes allowed (0) exceeded for "+
		"quota 'volumes_gold'."), string(retype))
	assert.JSONEq(t, overLimitBody("Requested volume or snapshot exceeds allowed gigabytes quota. "+
		"Requested 1G, quota is 1G and 1G has been consumed."), string(restore))
	assert.Contains(t, string(unchanged), `"status":"available"`)
	assert.Contains(t, string(unchanged), `"size":1`)
	assert.Contains(t, string(unchanged), `"volume_type":"standard"`)
	assert.Contains(t, string(backupAfter), `"status":"available"`)

	transfer := f.send(t, http.MethodPost, projectPath+"/os-volume-transfer",
		fmt.Sprintf(`{"transfer":{"volume_id":%q}}`, fixtureVolumeID), f.owner, http.StatusAccepted)
	var created struct {
		Transfer struct {
			ID      string `json:"id"`
			AuthKey string `json:"auth_key"`
		} `json:"transfer"`
	}
	require.NoError(t, json.Unmarshal(transfer, &created))
	f.send(t, http.MethodPut, adminPath+"/os-quota-sets/"+f.adminProject, `{"quota_set":{"gigabytes":0}}`, f.admin,
		http.StatusOK)
	accept := fmt.Sprintf(`{"accept":{"auth_key":%q}}`, created.Transfer.AuthKey)

	status, headers, refused := request(t, f.instance, http.MethodPost,
		adminPath+"/os-volume-transfer/"+created.Transfer.ID+"/accept", accept, f.admin)
	held := f.send(t, http.MethodGet, ownerVolume, "", f.owner, http.StatusOK)

	assert.Equal(t, http.StatusRequestEntityTooLarge, status)
	assert.Equal(t, "0", headers.Get("Retry-After"))
	assert.JSONEq(t, overLimitBody("Requested volume or snapshot exceeds allowed gigabytes quota. "+
		"Requested 1G, quota is 0G and 0G has been consumed."), string(refused))
	assert.Contains(t, string(held), `"status":"awaiting-transfer"`)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L223-L245
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L688-L703
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/utils.py#L571-L580
func TestVolumeSummaryAllTenantsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	versioned := func(headers map[string]string) map[string]string {
		return map[string]string{"X-Auth-Token": headers["X-Auth-Token"], "OpenStack-API-Version": "volume 3.12"}
	}
	adminSummary := volumePath + "/" + f.adminProject + "/volumes/summary"
	memberSummary := volumePath + "/" + f.project + "/volumes/summary"

	own := f.send(t, http.MethodGet, adminSummary, "", versioned(f.admin), http.StatusOK)
	all := f.send(t, http.MethodGet, adminSummary+"?all_tenants=True", "", versioned(f.admin), http.StatusOK)
	invalid := f.send(t, http.MethodGet, adminSummary+"?all_tenants=maybe", "", versioned(f.admin),
		http.StatusBadRequest)
	member := f.send(t, http.MethodGet, memberSummary+"?all_tenants=maybe", "", versioned(f.owner), http.StatusOK)

	assert.JSONEq(t, `{"volume-summary":{"total_count":0,"total_size":0}}`, string(own))
	assert.JSONEq(t, `{"volume-summary":{"total_count":1,"total_size":1}}`, string(all))
	assert.JSONEq(t, cinderBadRequest("Value 'maybe' for 'all_tenants' is not a boolean."), string(invalid))
	assert.JSONEq(t, `{"volume-summary":{"total_count":1,"total_size":1}}`, string(member))
}
