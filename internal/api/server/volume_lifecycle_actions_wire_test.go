package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func snapshotStatusBody(t *testing.T, data []byte) (string, string) {
	t.Helper()
	var detail struct {
		Snapshot struct {
			Status   string `json:"status"`
			Progress string `json:"os-extended-snapshot-attributes:progress"`
		} `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal(data, &detail))
	return detail.Snapshot.Status, detail.Snapshot.Progress
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/snapshot_actions.py#L35-L95
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/validators.py#L185-L197
func TestSnapshotStatusUpdateWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.project + "/snapshots"
	created := f.send(t, http.MethodPost, collection,
		fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, fixtureVolumeID), f.owner, http.StatusAccepted)
	snapshot := collection + "/" + createdID(t, created, "snapshot")
	action := snapshot + "/action"
	show := func() (string, string) {
		return snapshotStatusBody(t, f.send(t, http.MethodGet, snapshot, "", f.owner, http.StatusOK))
	}

	for _, test := range []struct {
		name, body, message string
	}{
		{"progress word", `{"os-update_snapshot_status":{"status":"creating","progress":"half"}}`,
			"Invalid input received: progress must be an integer percentage"},
		{"progress range", `{"os-update_snapshot_status":{"status":"creating","progress":"101%"}}`,
			"Invalid input received: progress must be an integer percentage between 0 and 100"},
		{"progress unit", `{"os-update_snapshot_status":{"status":"creating","progress":"50"}}`,
			"Invalid input received: progress must be an integer percentage between 0 and 100"},
		{"target status", `{"os-update_snapshot_status":{"status":"deleting"}}`,
			"Provided snapshot status deleting not allowed for snapshot with status creating."},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodPost, action, test.body, f.owner, http.StatusBadRequest)

			assert.JSONEq(t, cinderBadRequest(test.message), string(body))
		})
	}

	reported := f.send(t, http.MethodPost, action,
		`{"os-update_snapshot_status":{"status":"creating","progress":"40%"}}`, f.owner, http.StatusAccepted)
	creatingStatus, creatingProgress := show()
	f.send(t, http.MethodPost, action, `{"os-update_snapshot_status":{"status":"available"}}`,
		f.owner, http.StatusAccepted)
	availableStatus, availableProgress := show()
	settled := f.send(t, http.MethodPost, action, `{"os-update_snapshot_status":{"status":"error"}}`,
		f.owner, http.StatusBadRequest)

	assert.Empty(t, reported)
	assert.Equal(t, "creating", creatingStatus)
	assert.Equal(t, "40%", creatingProgress)
	assert.Equal(t, "available", availableStatus)
	assert.Equal(t, "40%", availableProgress)
	assert.JSONEq(t, cinderBadRequest("Snapshot status available not allowed for update_snapshot_status"),
		string(settled))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/snapshot_unmanage.py#L37-L64
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1228-L1260
func TestSnapshotUnmanageWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.project + "/snapshots"
	created := f.send(t, http.MethodPost, collection,
		fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, fixtureVolumeID), f.owner, http.StatusAccepted)
	id := createdID(t, created, "snapshot")
	action := collection + "/" + id + "/action"
	administered := volumePath + "/" + f.adminProject + "/snapshots/" + id + "/action"
	unmanage := `{"os-unmanage":null}`

	refused := f.send(t, http.MethodPost, action, unmanage, f.owner, http.StatusForbidden)
	busy := f.send(t, http.MethodPost, administered, unmanage, f.admin, http.StatusBadRequest)
	completeVolumeControl(t, f, snapshotControlPath(id, "complete-create"))
	accepted := f.send(t, http.MethodPost, administered, unmanage, f.admin, http.StatusAccepted)
	gone := f.send(t, http.MethodGet, collection+"/"+id, "", f.owner, http.StatusNotFound)

	assertCinderPolicyRefusal(t, refused, "snapshot_extension:snapshot_unmanage")
	assert.JSONEq(t, cinderBadRequest(
		"Invalid snapshot: Snapshot status must be available or error and must not be part of a group."),
		string(busy))
	assert.Empty(t, accepted)
	assert.JSONEq(t, faultBody("itemNotFound", 404, "Snapshot "+id+" could not be found."), string(gone))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L185-L200
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1821-L1863
func TestVolumeMigrationCompletionWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.project + "/volumes"
	created := f.send(t, http.MethodPost, collection, `{"volume":{"size":1}}`, f.owner, http.StatusAccepted)
	replacement := createdID(t, created, "volume")
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+replacement+"/complete-create")
	source := collection + "/" + fixtureVolumeID
	action := source + "/action"
	administered := volumePath + "/" + f.adminProject + "/volumes/" + fixtureVolumeID + "/action"
	complete := fmt.Sprintf(`{"os-migrate_volume_completion":{"new_volume":%q}}`, replacement)
	status := func(id string) string {
		var detail struct {
			Volume struct {
				Status string `json:"status"`
			} `json:"volume"`
		}
		data := f.send(t, http.MethodGet, collection+"/"+id, "", f.owner, http.StatusOK)
		require.NoError(t, json.Unmarshal(data, &detail))
		return detail.Volume.Status
	}
	f.send(t, http.MethodPost, action,
		`{"os-attach":{"instance_uuid":"0f3b6c1e-8a42-4d4f-9c55-3e2f1a7b9d60","mountpoint":"/dev/vdc"}}`,
		f.owner, http.StatusAccepted)

	refused := f.send(t, http.MethodPost, action, complete, f.owner, http.StatusForbidden)
	missing := f.send(t, http.MethodPost, administered,
		fmt.Sprintf(`{"os-migrate_volume_completion":{"new_volume":%q}}`, missingSourceID),
		f.admin, http.StatusNotFound)
	aborted := f.send(t, http.MethodPost, administered,
		fmt.Sprintf(`{"os-migrate_volume_completion":{"new_volume":%q,"error":true}}`, replacement),
		f.admin, http.StatusOK)
	keptStatus := status(fixtureVolumeID)
	swapped := f.send(t, http.MethodPost, administered, complete, f.admin, http.StatusOK)

	saved := fmt.Sprintf(`{"save_volume_id":%q}`, replacement)
	assertCinderPolicyRefusal(t, refused, "volume_extension:volume_admin_actions:migrate_volume_completion")
	assert.JSONEq(t, faultBody("itemNotFound", 404, "Volume "+missingSourceID+" could not be found."),
		string(missing))
	assert.JSONEq(t, saved, string(aborted))
	assert.Equal(t, "in-use", keptStatus)
	assert.JSONEq(t, saved, string(swapped))
	assert.Equal(t, "available", status(fixtureVolumeID))
	assert.Equal(t, "in-use", status(replacement))

	f.send(t, http.MethodPost, administered, `{"os-reset_status":{"migration_status":"migrating"}}`,
		f.admin, http.StatusAccepted)
	migrating := f.send(t, http.MethodPost, administered, complete, f.admin, http.StatusBadRequest)

	assert.JSONEq(t, cinderBadRequest("Invalid volume: Destination volume not mid-migration."), string(migrating))
}
