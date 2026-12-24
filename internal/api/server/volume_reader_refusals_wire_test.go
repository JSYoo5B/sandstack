package server_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/policies/volume_actions.py
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/policies/backups.py
func TestVolumeReaderOnlyTokenIsRefusedRevertAndBackupUpdateWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.project
	at := func(headers map[string]string) map[string]string {
		versioned := maps.Clone(headers)
		versioned["OpenStack-API-Version"] = "volume 3.40"
		return versioned
	}
	snapshot := createdResourceID(t, "snapshot", f.send(t, http.MethodPost, projectPath+"/snapshots",
		fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, fixtureVolumeID), at(f.owner), http.StatusAccepted))
	completeVolumeControl(t, f, "/_sandstack/volume/snapshots/"+snapshot+"/complete-create")
	backup := createdResourceID(t, "backup", f.send(t, http.MethodPost, projectPath+"/backups",
		fmt.Sprintf(`{"backup":{"volume_id":%q}}`, fixtureVolumeID), at(f.owner), http.StatusAccepted))

	revert := f.send(t, http.MethodPost, projectPath+"/volumes/"+fixtureVolumeID+"/action",
		fmt.Sprintf(`{"revert":{"snapshot_id":%q}}`, snapshot), at(f.reader), http.StatusForbidden)
	update := f.send(t, http.MethodPut, projectPath+"/backups/"+backup,
		`{"backup":{"name":"renamed"}}`, at(f.reader), http.StatusForbidden)

	assertCinderPolicyRefusal(t, revert, "volume:revert_to_snapshot")
	assertCinderPolicyRefusal(t, update, "backup:update")
}

func TestVolumeReaderOnlyTokenCannotDeleteAMessageWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.project
	at := func(headers map[string]string) map[string]string {
		versioned := maps.Clone(headers)
		versioned["OpenStack-API-Version"] = "volume 3.3"
		return versioned
	}
	f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/types",
		`{"volume_type":{"name":"elsewhere","extra_specs":{"volume_backend_name":"lvm"}}}`, f.admin, http.StatusOK)
	f.send(t, http.MethodPost, projectPath+"/volumes",
		`{"volume":{"size":1,"volume_type":"elsewhere"}}`, f.owner, http.StatusAccepted)
	var listed struct {
		Messages []volumeUserMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodGet, projectPath+"/messages", "", at(f.reader), http.StatusOK), &listed))
	require.Len(t, listed.Messages, 1)
	message := projectPath + "/messages/" + listed.Messages[0].ID

	refused := f.send(t, http.MethodDelete, message, "", at(f.reader), http.StatusForbidden)

	assertCinderPolicyRefusal(t, refused, "message:delete")
	f.send(t, http.MethodGet, message, "", at(f.reader), http.StatusOK)
}
