package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1238-L1256
func TestCinderSnapshotDeleteStateConflictWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.project + "/snapshots"
	created := f.send(t, http.MethodPost, base,
		fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, fixtureVolumeID), f.owner, http.StatusAccepted)

	data := f.send(t, http.MethodDelete, base+"/"+createdID(t, created, "snapshot"), "", f.owner,
		http.StatusBadRequest)

	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid snapshot: Snapshot status must be `+
		`available or error and must not be part of a group."}}`, string(data))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L500-L538
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/sqlalchemy/api.py#L3337-L3352
func TestCinderCascadeDeleteOfGroupSnapshotVolumeWire(t *testing.T) {
	for _, force := range []bool{false, true} {
		wire, volume, earlier := leftGroupSnapshotVolume(t)
		path := "/volumes/" + volume + "?cascade=true"

		var data []byte
		if force {
			data = wire.admin(t, http.MethodDelete, path+"&force=true", "", http.StatusBadRequest)
		} else {
			data = wire.member(t, http.MethodDelete, path, "", http.StatusBadRequest)
		}
		shown := wire.member(t, http.MethodGet, "/volumes/"+volume, "", http.StatusOK)

		assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid volume: Failed to update snapshot."}}`,
			string(data), "force %t", force)
		var body map[string]map[string]any
		require.NoError(t, json.Unmarshal(shown, &body))
		assert.Equal(t, "error_deleting", body["volume"]["status"], "force %t", force)
		kept := wire.member(t, http.MethodGet, "/snapshots/"+earlier, "", http.StatusOK)
		require.NoError(t, json.Unmarshal(kept, &body))
		assert.Equal(t, "deleting", body["snapshot"]["status"], "force %t", force)
		assert.Len(t, listedSnapshots(t, wire), 2, "force %t", force)
	}
}

func leftGroupSnapshotVolume(t *testing.T) (genericGroupWire, string, string) {
	t.Helper()
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	group := wire.group(t, wire.groupType(t, "cascade"))
	volume := wire.volume(t, fmt.Sprintf(
		`{"volume":{"size":1,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+volume+"/complete-create")
	wire.member(t, http.MethodPost, "/snapshots",
		fmt.Sprintf(`{"snapshot":{"volume_id":%q,"name":"\u001c earlier \u001f"}}`, volume), http.StatusAccepted)
	var earlier struct {
		Snapshots []struct{ ID, Name, Status string }
	}
	require.NoError(t, json.Unmarshal(wire.member(t, http.MethodGet, "/snapshots", "", http.StatusOK), &earlier))
	require.Len(t, earlier.Snapshots, 1)
	assert.Equal(t, "earlier", earlier.Snapshots[0].Name)
	completeVolumeControl(t, wire.f,
		"/_sandstack/volume/snapshots/"+earlier.Snapshots[0].ID+"/complete-create")
	wire.member(t, http.MethodPost, "/group_snapshots",
		fmt.Sprintf(`{"group_snapshot":{"group_id":%q}}`, group), http.StatusAccepted)
	wire.member(t, http.MethodPut, "/groups/"+group,
		fmt.Sprintf(`{"group":{"remove_volumes":%q}}`, volume), http.StatusAccepted)

	return wire, volume, earlier.Snapshots[0].ID
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L3337-L3352
func TestCascadeDeleteRefusesUnsettledGroupSnapshotWire(t *testing.T) {
	wire, volume, earlier := leftGroupSnapshotVolume(t)
	var listed struct{ Snapshots []struct{ ID string } }
	require.NoError(t, json.Unmarshal(wire.member(t, http.MethodGet, "/snapshots", "", http.StatusOK), &listed))
	for _, snapshot := range listed.Snapshots {
		if snapshot.ID != earlier {
			wire.admin(t, http.MethodPost, "/snapshots/"+snapshot.ID+"/action",
				`{"os-reset_status":{"status":"creating"}}`, http.StatusAccepted)
		}
	}

	data := wire.member(t, http.MethodDelete, "/volumes/"+volume+"?cascade=true", "", http.StatusBadRequest)
	shown := wire.member(t, http.MethodGet, "/volumes/"+volume, "", http.StatusOK)
	kept := wire.member(t, http.MethodGet, "/snapshots/"+earlier, "", http.StatusOK)

	assert.Contains(t, string(data), "must not be migrating, attached, belong to a group, have snapshots")
	assert.NotContains(t, string(shown), "error_deleting")
	assert.Contains(t, string(kept), `"status":"available"`)
}
