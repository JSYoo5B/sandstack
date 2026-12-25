package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Cinder looks up consistencygroup_id first and then replaces it with group_id.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L421-L434
func TestVolumeCreatePrefersGroupIDOverConsistencyGroupIDWire(t *testing.T) {
	wire := consistencyGroupVolumesWire{genericGroupWire{newVolumePolicyWireFixture(t)}}
	consistency := wire.consistencyGroup(t, "__DEFAULT__")
	group := wire.group(t, wire.groupType(t, "ordinary"))
	body := func(groupID, consistencyID string) string {
		return fmt.Sprintf(`{"volume":{"size":1,"volume_type":"__DEFAULT__","group_id":%s,"consistencygroup_id":%s}}`,
			groupID, consistencyID)
	}
	quoted := func(id string) string { return `"` + id + `"` }
	fault := func(message string) string {
		data, _ := json.Marshal(map[string]any{"itemNotFound": map[string]any{"code": 404, "message": message}})
		return string(data)
	}

	both := wire.volume(t, body(quoted(group), quoted(consistency)))
	null := wire.volume(t, body("null", quoted(consistency)))
	missingConsistency := wire.member(t, http.MethodPost, "/volumes",
		body(quoted(group), quoted(absentGroupID)), http.StatusNotFound)
	missingGroup := wire.member(t, http.MethodPost, "/volumes",
		body(quoted(absentGroupSnapshotID), quoted(consistency)), http.StatusNotFound)
	missingBoth := wire.member(t, http.MethodPost, "/volumes",
		body(quoted(absentGroupSnapshotID), quoted(absentGroupID)), http.StatusNotFound)

	assert.Equal(t, group, wire.shown(t, "/volumes/"+both, "volume")["group_id"])
	assert.Equal(t, consistency, wire.shown(t, "/volumes/"+null, "volume")["group_id"])
	assert.JSONEq(t, fault("Group "+absentGroupID+" could not be found."), string(missingConsistency))
	assert.JSONEq(t, fault("Group "+absentGroupSnapshotID+" could not be found."), string(missingGroup))
	assert.JSONEq(t, fault("Group "+absentGroupID+" could not be found."), string(missingBoth))
}
