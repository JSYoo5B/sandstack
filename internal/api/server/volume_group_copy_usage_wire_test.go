package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func gigabytesInUse(t *testing.T, wire genericGroupWire, resource string) int {
	t.Helper()
	var body struct {
		QuotaSet map[string]json.RawMessage `json:"quota_set"`
	}
	require.NoError(t, json.Unmarshal(
		wire.admin(t, http.MethodGet, "/os-quota-sets/"+wire.f.project+"?usage=true", "", http.StatusOK), &body))
	var usage struct {
		InUse int `json:"in_use"`
	}
	require.NoError(t, json.Unmarshal(body.QuotaSet[resource], &usage))
	return usage.InUse
}

func TestVolumeGroupSnapshotCopyLeavesGigabytesUsageWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	group := wire.group(t, wire.groupType(t, "ordinary"))
	volume := wire.volume(t, fmt.Sprintf(`{"volume":{"size":2,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+volume+"/complete-create")
	snapshot := createdResourceID(t, "group_snapshot", wire.member(t, http.MethodPost, "/group_snapshots",
		fmt.Sprintf(`{"group_snapshot":{"group_id":%q}}`, group), http.StatusAccepted))
	before := gigabytesInUse(t, wire, "gigabytes")
	typedBefore := gigabytesInUse(t, wire, "gigabytes___DEFAULT__")
	volumesBefore := gigabytesInUse(t, wire, "volumes")

	copied := createdResourceID(t, "group", wire.member(t, http.MethodPost, "/groups/action",
		fmt.Sprintf(`{"create-from-src":{"group_snapshot_id":%q}}`, snapshot), http.StatusAccepted))
	after := gigabytesInUse(t, wire, "gigabytes")
	typed := gigabytesInUse(t, wire, "gigabytes___DEFAULT__")
	volumesAfter := gigabytesInUse(t, wire, "volumes")
	limits := wire.member(t, http.MethodGet, "/limits", "", http.StatusOK)

	wire.member(t, http.MethodPost, "/groups/"+copied+"/action",
		`{"delete":{"delete-volumes":true}}`, http.StatusAccepted)
	deleted := gigabytesInUse(t, wire, "gigabytes")
	wire.member(t, http.MethodDelete, "/group_snapshots/"+snapshot, "", http.StatusAccepted)
	wire.member(t, http.MethodPost, "/groups/"+group+"/action",
		`{"delete":{"delete-volumes":true}}`, http.StatusAccepted)
	floored := gigabytesInUse(t, wire, "gigabytes")
	wire.volume(t, `{"volume":{"size":5}}`)

	assert.Equal(t, before, after)
	assert.Equal(t, typedBefore, typed)
	assert.Equal(t, volumesBefore+1, volumesAfter)
	assert.Contains(t, string(limits), fmt.Sprintf(`"totalGigabytesUsed":%d`, before))
	assert.Equal(t, before-2, deleted)
	assert.Zero(t, floored)
	assert.Equal(t, 5, gigabytesInUse(t, wire, "gigabytes"))
}

func TestVolumeGroupSnapshotHiddenTypeWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	typeID := createdResourceID(t, "volume_type", wire.admin(t, http.MethodPost, "/types",
		`{"volume_type":{"name":"shared"}}`, http.StatusOK))
	group := createdResourceID(t, "group", wire.member(t, http.MethodPost, "/groups", fmt.Sprintf(
		`{"group":{"group_type":%q,"volume_types":[%q]}}`, wire.groupType(t, "ordinary"), typeID),
		http.StatusAccepted))
	volume := wire.volume(t, fmt.Sprintf(`{"volume":{"size":1,"group_id":%q,"volume_type":%q}}`, group, typeID))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+volume+"/complete-create")
	wire.admin(t, http.MethodPut, "/types/"+typeID,
		`{"volume_type":{"is_public":false}}`, http.StatusOK)
	wire.admin(t, http.MethodPut, "/os-quota-sets/"+wire.f.project,
		`{"quota_set":{"snapshots":0}}`, http.StatusOK)

	refused := wire.member(t, http.MethodPost, "/group_snapshots",
		fmt.Sprintf(`{"group_snapshot":{"group_id":%q}}`, group), http.StatusNotFound)
	listed := wire.member(t, http.MethodGet, "/group_snapshots", "", http.StatusOK)

	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Volume type `+typeID+` could not be found."}}`,
		string(refused))
	assert.JSONEq(t, `{"group_snapshots":[]}`, string(listed))
}
