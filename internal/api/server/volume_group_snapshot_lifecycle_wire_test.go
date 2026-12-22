package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type groupSnapshotWire struct {
	ID            string  `json:"id"`
	VolumeID      string  `json:"volume_id"`
	GroupSnapshot *string `json:"group_snapshot_id"`
	Status        string  `json:"status"`
	Name          string  `json:"name"`
}

func listedSnapshots(t *testing.T, wire genericGroupWire) []groupSnapshotWire {
	t.Helper()
	var listed struct {
		Snapshots []groupSnapshotWire `json:"snapshots"`
	}
	require.NoError(t, json.Unmarshal(wire.member(t, http.MethodGet, "/snapshots/detail", "", http.StatusOK), &listed))
	return listed.Snapshots
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/group_snapshots.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/cgsnapshots.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py
func TestVolumeGroupSnapshotLifecycleWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	typeID := wire.groupType(t, "ordinary")
	group := wire.group(t, typeID)
	create := fmt.Sprintf(`{"group_snapshot":{"group_id":%q,"name":"copy"}}`, group)

	empty := wire.member(t, http.MethodPost, "/group_snapshots", create, http.StatusBadRequest)
	volume := wire.volume(t, fmt.Sprintf(
		`{"volume":{"size":1,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+volume+"/complete-create")
	created := wire.member(t, http.MethodPost, "/group_snapshots", create, http.StatusAccepted)
	id := createdResourceID(t, "group_snapshot", created)
	path := "/group_snapshots/" + id
	members := listedSnapshots(t, wire)
	require.Len(t, members, 1)
	member := "/snapshots/" + members[0].ID

	shown := wire.member(t, http.MethodGet, path, "", http.StatusOK)
	listed := wire.member(t, http.MethodGet, "/group_snapshots?limit=1", "", http.StatusOK)
	cgsnapshots := wire.member(t, http.MethodGet, "/cgsnapshots/detail", "", http.StatusOK)
	kept := wire.member(t, http.MethodDelete, member, "", http.StatusBadRequest)
	forced := wire.admin(t, http.MethodPost, member+"/action", `{"os-force_delete":{}}`, http.StatusBadRequest)
	cascaded := wire.member(t, http.MethodDelete, "/volumes/"+volume+"?cascade=true", "", http.StatusBadRequest)
	held := wire.member(t, http.MethodPost, "/groups/"+group+"/action",
		`{"delete":{"delete-volumes":true}}`, http.StatusBadRequest)
	wire.member(t, http.MethodPost, path+"/action", `{"reset_status":{"status":"error"}}`, http.StatusForbidden)
	wire.admin(t, http.MethodPost, path+"/action", `{"reset_status":{"status":"creating"}}`, http.StatusAccepted)
	busy := wire.member(t, http.MethodDelete, path, "", http.StatusBadRequest)
	wire.admin(t, http.MethodPost, path+"/action", `{"reset_status":{"status":"available"}}`, http.StatusAccepted)
	wire.member(t, http.MethodDelete, path, "", http.StatusAccepted)
	wire.member(t, http.MethodGet, path, "", http.StatusNotFound)

	assert.Contains(t, string(empty), "No group snapshot will be created.")
	assert.JSONEq(t, fmt.Sprintf(
		`{"group_snapshot":{"id":%q,"name":"copy","group_type_id":%q}}`, id, typeID), string(created))
	assert.Equal(t, volume, members[0].VolumeID)
	assert.Equal(t, "available", members[0].Status)
	assert.Equal(t, "copy", members[0].Name)
	require.NotNil(t, members[0].GroupSnapshot)
	assert.Equal(t, id, *members[0].GroupSnapshot)
	assert.Contains(t, string(shown), `"group_id":"`+group+`"`)
	assert.Contains(t, string(shown), `"status":"available"`)
	assert.Contains(t, string(listed), `"group_snapshot_links":[{"href":`)
	assert.NotContains(t, string(listed), "group_type_id")
	assert.Contains(t, string(cgsnapshots), `"consistencygroup_id":"`+group+`"`)
	assert.Contains(t, string(kept), "must not be part of a group.")
	assert.Contains(t, string(forced), "Invalid snapshot: Snapshot  must not be part of a group.")
	assert.Contains(t, string(cascaded), "belong to a group")
	assert.Contains(t, string(held), "Group has existing snapshots.")
	assert.Contains(t, string(busy), "GroupSnapshot status must be available or error")
	assert.Empty(t, listedSnapshots(t, wire))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/cgsnapshots.py
func TestVolumeCgsnapshotOfGroupWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	group := wire.group(t, wire.groupType(t, "ordinary"))
	volume := wire.volume(t, fmt.Sprintf(
		`{"volume":{"size":400,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+volume+"/complete-create")
	create := fmt.Sprintf(`{"cgsnapshot":{"consistencygroup_id":%q,"name":" c "}}`, group)

	created := wire.member(t, http.MethodPost, "/cgsnapshots", create, http.StatusAccepted)
	id := createdResourceID(t, "cgsnapshot", created)
	exceeded := wire.member(t, http.MethodPost, "/cgsnapshots", create, http.StatusRequestEntityTooLarge)
	wire.member(t, http.MethodDelete, "/cgsnapshots/"+id, "", http.StatusAccepted)

	assert.JSONEq(t, fmt.Sprintf(`{"cgsnapshot":{"id":%q,"name":"c"}}`, id), string(created))
	assert.Contains(t, string(exceeded), "overLimit")
	assert.Empty(t, listedSnapshots(t, wire))
}
