package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/groups.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py
func TestVolumeGroupReplicationRefusalWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	typeID := wire.groupType(t, "ordinary")
	action := "/groups/" + wire.group(t, typeID) + "/action"
	refusals := func() []string {
		var messages []string
		for _, body := range []string{
			`{"enable_replication":{}}`, `{"disable_replication":{}}`,
			`{"failover_replication":{}}`, `{"list_replication_targets":{}}`,
		} {
			messages = append(messages, string(wire.member(t, http.MethodPost, action, body, http.StatusBadRequest)))
		}
		return messages
	}

	plain := refusals()
	wire.admin(t, http.MethodPost, "/group_types/"+typeID+"/group_specs",
		`{"group_specs":{"group_replication_enabled":"<is> True"}}`, http.StatusAccepted)
	untyped := refusals()

	for i := range plain {
		assert.Contains(t, plain[i], "is not a replication group type.")
		assert.Contains(t, untyped[i], "does not have 'replication_enabled' spec key set to")
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py
func TestVolumeGroupedVolumeRefusalWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	group := wire.group(t, wire.groupType(t, "ordinary"))
	volume := wire.volume(t, fmt.Sprintf(
		`{"volume":{"size":1,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+volume+"/complete-create")
	path, remove := "/volumes/"+volume, `{"delete":{"delete-volumes":true}}`
	deleteGroup := func() string {
		return string(wire.member(t, http.MethodPost, "/groups/"+group+"/action", remove, http.StatusBadRequest))
	}

	wire.admin(t, http.MethodPost, "/types", `{"volume_type":{"name":"other"}}`, http.StatusOK)
	retyped := wire.member(t, http.MethodPost, path+"/action",
		`{"os-retype":{"new_type":"other"}}`, http.StatusBadRequest)
	migrated := wire.admin(t, http.MethodPost, path+"/action",
		`{"os-migrate_volume":{"host":"sandstack@sandstack#other"}}`, http.StatusBadRequest)
	wire.member(t, http.MethodPost, "/snapshots",
		fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, volume), http.StatusAccepted)
	snapshotted := deleteGroup()
	wire.member(t, http.MethodPost, path+"/action", `{"os-attach":{"instance_uuid":`+
		`"11111111-1111-4111-8111-111111111111","mountpoint":"/dev/vdb"}}`, http.StatusAccepted)
	attached := deleteGroup()

	assert.Contains(t, string(retyped), "not be part of an active migration or a consistency group")
	assert.Contains(t, string(migrated), "Invalid volume: Volume "+volume)
	assert.Contains(t, snapshotted, "Volume in group still has dependent snapshots.")
	assert.Contains(t, attached, "Volume in group "+group+" is attached. Need to detach first.")
}
