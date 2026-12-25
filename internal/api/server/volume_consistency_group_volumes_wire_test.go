package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type consistencyGroupVolumesWire struct {
	genericGroupWire
}

func (w consistencyGroupVolumesWire) consistencyGroup(t *testing.T, volumeType string) string {
	t.Helper()
	id := createdResourceID(t, "consistencygroup", w.member(t, http.MethodPost, "/consistencygroups",
		fmt.Sprintf(`{"consistencygroup":{"volume_types":%q}}`, volumeType), http.StatusAccepted))
	w.member(t, http.MethodPut, "/consistencygroups/"+id, `{"consistencygroup":{"name":"ready"}}`, http.StatusAccepted)
	return id
}

func (w consistencyGroupVolumesWire) joinedVolume(t *testing.T, group string) string {
	t.Helper()
	id := w.volume(t, fmt.Sprintf(
		`{"volume":{"size":1,"volume_type":"__DEFAULT__","consistencygroup_id":%q}}`, group))
	completeVolumeControl(t, w.f, volumeCompleteCreatePath(id))
	return id
}

func (w consistencyGroupVolumesWire) shown(t *testing.T, path, key string) map[string]any {
	t.Helper()
	var body map[string]map[string]any
	require.NoError(t, json.Unmarshal(w.member(t, http.MethodGet, path, "", http.StatusOK), &body))
	return body[key]
}

func (w consistencyGroupVolumesWire) statuses(t *testing.T, group string, volumes ...string) []any {
	t.Helper()
	statuses := []any{w.shown(t, "/consistencygroups/"+group, "consistencygroup")["status"]}
	for _, volume := range volumes {
		statuses = append(statuses, w.shown(t, "/volumes/"+volume, "volume")["status"])
	}
	return statuses
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L286-L296
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/views/volumes.py#L168-L176
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/group/api.py#L519-L604
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3873-L3883
func TestVolumeInConsistencyGroupWire(t *testing.T) {
	wire := consistencyGroupVolumesWire{genericGroupWire{newVolumePolicyWireFixture(t)}}
	group := wire.consistencyGroup(t, "__DEFAULT__")
	volume := wire.joinedVolume(t, group)

	shown := wire.shown(t, "/volumes/"+volume, "volume")
	untyped := wire.member(t, http.MethodPost, "/volumes",
		fmt.Sprintf(`{"volume":{"size":1,"consistencygroup_id":%q}}`, group), http.StatusBadRequest)
	wire.member(t, http.MethodDelete, "/volumes/"+volume, "", http.StatusBadRequest)
	kept := wire.member(t, http.MethodPost, "/consistencygroups/"+group+"/delete", `{}`, http.StatusBadRequest)
	usedBefore := gigabytesInUse(t, wire.genericGroupWire, "volumes")
	wire.member(t, http.MethodPost, "/consistencygroups/"+group+"/delete",
		`{"consistencygroup":{"force":true}}`, http.StatusAccepted)

	assert.Equal(t, group, shown["consistencygroup_id"])
	assert.Equal(t, group, shown["group_id"])
	assert.JSONEq(t, cinderBadRequest(
		"Invalid input received: volume_type must be provided when creating a volume in a group."), string(untyped))
	assert.JSONEq(t, cinderBadRequest("Invalid Group: Group "+group+
		" still contains volumes. The delete-volumes flag is required to delete it."), string(kept))
	assert.Equal(t, []any{"error", "error"}, wire.statuses(t, group, volume))
	assert.Equal(t, usedBefore, gigabytesInUse(t, wire.genericGroupWire, "volumes"))
	assert.Equal(t, 1, gigabytesInUse(t, wire.genericGroupWire, "groups"))
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4141-L4160
func TestVolumeRemovedFromConsistencyGroupWire(t *testing.T) {
	wire := consistencyGroupVolumesWire{genericGroupWire{newVolumePolicyWireFixture(t)}}
	group := wire.consistencyGroup(t, "__DEFAULT__")
	removed, other := wire.joinedVolume(t, group), wire.joinedVolume(t, group)

	wire.member(t, http.MethodPut, "/consistencygroups/"+group,
		fmt.Sprintf(`{"consistencygroup":{"remove_volumes":%q}}`, removed), http.StatusAccepted)

	assert.Equal(t, []any{"error", "error", "available"}, wire.statuses(t, group, removed, other))
	assert.Equal(t, group, wire.shown(t, "/volumes/"+removed, "volume")["group_id"])
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4207-L4262
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4377-L4434
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/driver.py#L2577-L2621
func TestConsistencyGroupSnapshotWire(t *testing.T) {
	wire := consistencyGroupVolumesWire{genericGroupWire{newVolumePolicyWireFixture(t)}}
	group := wire.consistencyGroup(t, "__DEFAULT__")
	volume := wire.joinedVolume(t, group)
	status := func(snapshot string) []string {
		statuses := []string{fmt.Sprint(wire.shown(t, "/cgsnapshots/"+snapshot, "cgsnapshot")["status"])}
		for _, member := range listedSnapshots(t, wire.genericGroupWire) {
			statuses = append(statuses, member.Status)
		}
		return statuses
	}

	snapshot := createdResourceID(t, "cgsnapshot", wire.member(t, http.MethodPost, "/cgsnapshots",
		fmt.Sprintf(`{"cgsnapshot":{"consistencygroup_id":%q}}`, group), http.StatusAccepted))
	created := status(snapshot)
	wire.member(t, http.MethodDelete, "/cgsnapshots/"+snapshot, "", http.StatusBadRequest)
	held := wire.member(t, http.MethodPost, "/consistencygroups/"+group+"/delete",
		`{"consistencygroup":{"force":true}}`, http.StatusBadRequest)
	copied := wire.member(t, http.MethodPost, "/consistencygroups/create_from_src",
		fmt.Sprintf(`{"consistencygroup-from-src":{"cgsnapshot_id":%q}}`, snapshot), http.StatusBadRequest)
	wire.admin(t, http.MethodPost, "/group_snapshots/"+snapshot+"/action",
		`{"reset_status":{"status":"error"}}`, http.StatusAccepted)
	wire.member(t, http.MethodDelete, "/cgsnapshots/"+snapshot, "", http.StatusAccepted)

	assert.Equal(t, []string{"creating", "creating"}, created)
	assert.JSONEq(t, cinderBadRequest("Invalid Group: Group has existing snapshots."), string(held))
	assert.Contains(t, string(copied), "Originating snapshot status must be one of 'available' values")
	assert.Equal(t, []string{"deleting", "deleting"}, status(snapshot))
	assert.Equal(t, []any{"available", "available"}, wire.statuses(t, group, volume))
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3551-L3601
func TestConsistencyGroupWithVolumesCopyWire(t *testing.T) {
	wire := consistencyGroupVolumesWire{genericGroupWire{newVolumePolicyWireFixture(t)}}
	source := wire.consistencyGroup(t, "__DEFAULT__")
	original := wire.joinedVolume(t, source)

	copied := createdResourceID(t, "consistencygroup", wire.member(t, http.MethodPost,
		"/consistencygroups/create_from_src",
		fmt.Sprintf(`{"consistencygroup-from-src":{"source_cgid":%q}}`, source), http.StatusAccepted))
	var members struct {
		Volumes []struct {
			Status        string `json:"status"`
			SourceVolume  string `json:"source_volid"`
			ConsistencyID string `json:"consistencygroup_id"`
		} `json:"volumes"`
	}
	require.NoError(t, json.Unmarshal(
		wire.member(t, http.MethodGet, "/volumes/detail?group_id="+copied, "", http.StatusOK), &members))
	wire.member(t, http.MethodPost, "/consistencygroups/"+source+"/delete",
		`{"consistencygroup":{"force":true}}`, http.StatusAccepted)

	require.Len(t, members.Volumes, 1)
	assert.Equal(t, "error", members.Volumes[0].Status)
	assert.Equal(t, original, members.Volumes[0].SourceVolume)
	assert.Equal(t, copied, members.Volumes[0].ConsistencyID)
	assert.Equal(t, []any{"error"}, wire.statuses(t, copied))
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L824-L829
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/volume_utils.py#L790-L792
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L629-L642
func TestVolumeInUnplacedGroupWire(t *testing.T) {
	wire := consistencyGroupVolumesWire{genericGroupWire{newVolumePolicyWireFixture(t)}}
	wire.admin(t, http.MethodPost, "/types",
		`{"volume_type":{"name":"elsewhere","extra_specs":{"volume_backend_name":"ceph"}}}`, http.StatusOK)
	group := wire.consistencyGroup(t, "elsewhere")
	usedBefore := gigabytesInUse(t, wire.genericGroupWire, "gigabytes")

	refused := wire.member(t, http.MethodPost, "/volumes", fmt.Sprintf(
		`{"volume":{"size":1,"volume_type":"elsewhere","consistencygroup_id":%q}}`, group), http.StatusBadRequest)

	assert.JSONEq(t, cinderBadRequest("Invalid volume: volume is not assigned to a host"), string(refused))
	left := listedGroupVolume(t, wire.genericGroupWire, group)
	assert.Equal(t, "creating", wire.shown(t, "/volumes/"+left, "volume")["status"])
	assert.Equal(t, usedBefore, gigabytesInUse(t, wire.genericGroupWire, "gigabytes"))
}

func listedGroupVolume(t *testing.T, wire genericGroupWire, group string) string {
	t.Helper()
	var listed struct {
		Volumes []struct {
			ID string `json:"id"`
		} `json:"volumes"`
	}
	require.NoError(t, json.Unmarshal(
		wire.member(t, http.MethodGet, "/volumes?group_id="+group, "", http.StatusOK), &listed))
	require.Len(t, listed.Volumes, 1)
	return listed.Volumes[0].ID
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/group/api.py#L250-L251
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/group/api.py#L332-L341
func TestFailedGroupCopyKeepsQuotaWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	group := wire.group(t, wire.groupType(t, "ordinary"))
	copyGroup := func(want int) []byte {
		return wire.member(t, http.MethodPost, "/groups/action",
			fmt.Sprintf(`{"create-from-src":{"source_group_id":%q}}`, group), want)
	}

	copyGroup(http.StatusBadRequest)
	afterEmpty := gigabytesInUse(t, wire, "groups")
	wire.volume(t, fmt.Sprintf(`{"volume":{"size":1,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group))
	refused := copyGroup(http.StatusBadRequest)
	afterMember := gigabytesInUse(t, wire, "groups")
	wire.admin(t, http.MethodPut, "/os-quota-sets/"+wire.f.project, `{"quota_set":{"groups":3}}`, http.StatusOK)
	exceeded := copyGroup(http.StatusBadRequest)

	assert.Equal(t, 2, afterEmpty)
	assert.Contains(t, string(refused), "Originating source volume status must be one of")
	assert.Equal(t, 3, afterMember)
	assert.Contains(t, string(exceeded), "Maximum number of groups allowed (3) exceeded")
}
