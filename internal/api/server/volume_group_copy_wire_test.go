package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type copiedGroup struct {
	Status        string   `json:"status"`
	Volumes       []string `json:"volumes"`
	GroupSnapshot *string  `json:"group_snapshot_id"`
	SourceGroup   *string  `json:"source_group_id"`
}

func shownGroup(t *testing.T, wire genericGroupWire, id string) copiedGroup {
	t.Helper()
	var shown struct {
		Group copiedGroup `json:"group"`
	}
	data := wire.member(t, http.MethodGet, "/groups/"+id+"?list_volume=true", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(data, &shown))
	return shown.Group
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/consistencygroups.py
func TestVolumeGroupCopyWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	group := wire.group(t, wire.groupType(t, "ordinary"))
	fromGroup := fmt.Sprintf(`{"create-from-src":{"source_group_id":%q,"name":" copy "}}`, group)

	empty := wire.member(t, http.MethodPost, "/groups/action", fromGroup, http.StatusBadRequest)
	volume := wire.volume(t, fmt.Sprintf(
		`{"volume":{"size":2,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group))
	unfinished := wire.member(t, http.MethodPost, "/groups/action", fromGroup, http.StatusBadRequest)
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+volume+"/complete-create")
	snapshot := createdResourceID(t, "group_snapshot", wire.member(t, http.MethodPost, "/group_snapshots",
		fmt.Sprintf(`{"group_snapshot":{"group_id":%q}}`, group), http.StatusAccepted))

	cloned := createdResourceID(t, "group", wire.member(t, http.MethodPost, "/groups/action",
		fromGroup, http.StatusAccepted))
	restored := createdResourceID(t, "group", wire.member(t, http.MethodPost, "/groups/action",
		fmt.Sprintf(`{"create-from-src":{"group_snapshot_id":%q}}`, snapshot), http.StatusAccepted))
	consistency := createdResourceID(t, "consistencygroup", wire.member(t, http.MethodPost,
		"/consistencygroups/create_from_src",
		fmt.Sprintf(`{"consistencygroup-from-src":{"cgsnapshot_id":%q}}`, snapshot), http.StatusAccepted))
	members := listedSnapshots(t, wire)
	require.Len(t, members, 1)
	wire.admin(t, http.MethodPost, "/snapshots/"+members[0].ID+"/action",
		`{"os-reset_status":{"status":"error"}}`, http.StatusAccepted)
	broken := wire.member(t, http.MethodPost, "/consistencygroups/create_from_src",
		fmt.Sprintf(`{"consistencygroup-from-src":{"cgsnapshot_id":%q}}`, snapshot), http.StatusBadRequest)
	wire.member(t, http.MethodPost, "/volumes", `{"volume":{"size":992}}`, http.StatusAccepted)
	over := wire.member(t, http.MethodPost, "/groups/action", fromGroup, http.StatusBadRequest)
	wire.admin(t, http.MethodPost, "/snapshots/"+members[0].ID+"/action",
		`{"os-reset_status":{"status":"available"}}`, http.StatusAccepted)
	wire.member(t, http.MethodPost, "/groups/action",
		fmt.Sprintf(`{"create-from-src":{"group_snapshot_id":%q}}`, snapshot), http.StatusAccepted)

	assert.Contains(t, string(empty), "Source Group is empty. No group will be created.")
	assert.Contains(t, string(unfinished), "Originating source volume status must be one of 'available, in-use'")
	assert.Contains(t, string(broken), "Originating snapshot status must be one of 'available' values")
	assert.Contains(t, string(over), "exceeds allowed gigabytes quota")
	for _, id := range []string{cloned, restored, consistency} {
		copied := shownGroup(t, wire, id)
		assert.Equal(t, "available", copied.Status)
		assert.Len(t, copied.Volumes, 1)
	}
	assert.Equal(t, group, *shownGroup(t, wire, cloned).SourceGroup)
	assert.Equal(t, snapshot, *shownGroup(t, wire, restored).GroupSnapshot)
}

// Cinder finishes the volumes of a copied group with the group, so none of them
// has a creation left to complete.
func TestCopiedGroupVolumesHaveNoPendingCreationWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	group := wire.group(t, wire.groupType(t, "ordinary"))
	volume := wire.volume(t, fmt.Sprintf(
		`{"volume":{"size":2,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group))
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(volume))
	cloned := createdResourceID(t, "group", wire.member(t, http.MethodPost, "/groups/action",
		fmt.Sprintf(`{"create-from-src":{"source_group_id":%q}}`, group), http.StatusAccepted))
	copies := shownGroup(t, wire, cloned).Volumes
	require.Len(t, copies, 1)
	wire.member(t, http.MethodPost, "/volumes/"+copies[0]+"/action",
		`{"os-extend":{"new_size":3}}`, http.StatusAccepted)

	refused, _, _ := request(t, wire.f.instance, http.MethodPut, volumeCompleteCreatePath(copies[0]), "", adminHeaders)

	assert.Equal(t, http.StatusConflict, refused)
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+copies[0]+"/complete-extend")
	assert.Zero(t, wire.reservedGigabytes(t))
}
