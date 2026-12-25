package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// unplaced returns a volume left in creating by a group that no backend took.
func (w genericGroupWire) unplaced(t *testing.T) (group, volume string) {
	t.Helper()
	w.admin(t, http.MethodPost, "/types",
		`{"volume_type":{"name":"elsewhere","extra_specs":{"volume_backend_name":"ceph"}}}`, http.StatusOK)
	group = createdResourceID(t, "group", w.member(t, http.MethodPost, "/groups", fmt.Sprintf(
		`{"group":{"group_type":%q,"volume_types":["__DEFAULT__","elsewhere"]}}`, w.groupType(t, "spread")),
		http.StatusAccepted))
	w.member(t, http.MethodPut, "/groups/"+group,
		`{"group":{"name":"ready"}}`, http.StatusAccepted)
	w.member(t, http.MethodPost, "/volumes", fmt.Sprintf(
		`{"volume":{"size":1,"volume_type":"__DEFAULT__","group_id":%q}}`, group), http.StatusBadRequest)
	return group, listedGroupVolume(t, w, group)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/group/api.py#L785-L794
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/volume_utils.py#L790-L792
func TestVolumeAddedWithoutAHostWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	unplacedGroup, _ := wire.unplaced(t)
	placedGroup := wire.group(t, wire.groupType(t, "ordinary"))
	placed := wire.volume(t, `{"volume":{"size":1,"volume_type":"__DEFAULT__"}}`)
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(placed))
	wire.admin(t, http.MethodPut, "/os-services/disable-log-reason",
		`{"binary":"cinder-volume","host":"sandstack@sandstack","disabled_reason":"upgrade"}`, http.StatusOK)
	hostless := wire.volume(t, `{"volume":{"size":1,"volume_type":"__DEFAULT__"}}`)
	wire.admin(t, http.MethodPost, "/volumes/"+hostless+"/action",
		`{"os-reset_status":{"status":"available"}}`, http.StatusAccepted)
	add := func(group, volume string, want int) string {
		return string(wire.member(t, http.MethodPut, "/groups/"+group,
			fmt.Sprintf(`{"group":{"add_volumes":%q}}`, volume), want))
	}

	toUnplaced := add(unplacedGroup, placed, http.StatusBadRequest)
	ofHostless := add(placedGroup, hostless, http.StatusBadRequest)
	add(placedGroup, placed, http.StatusAccepted)

	refusal := cinderBadRequest("Invalid volume: volume is not assigned to a host")
	assert.JSONEq(t, refusal, toUnplaced)
	assert.JSONEq(t, refusal, ofHostless)
	assert.Equal(t, placed, listedGroupVolume(t, wire, placedGroup))
}

// Cinder removes a volume without a host at once, whatever its status or group.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L429-L460
func TestUnplacedVolumeDeletionWire(t *testing.T) {
	for name, remove := range map[string]func(*testing.T, genericGroupWire, string, string){
		"by its project": func(t *testing.T, wire genericGroupWire, _, volume string) {
			wire.member(t, http.MethodDelete, "/volumes/"+volume, "", http.StatusAccepted)
		},
		"by force": func(t *testing.T, wire genericGroupWire, _, volume string) {
			wire.admin(t, http.MethodPost, "/volumes/"+volume+"/action", `{"os-force_delete":{}}`, http.StatusAccepted)
		},
		"after its group": func(t *testing.T, wire genericGroupWire, group, volume string) {
			wire.member(t, http.MethodPost, "/groups/"+group+"/action", `{"delete":{}}`, http.StatusAccepted)
			wire.member(t, http.MethodDelete, "/volumes/"+volume, "", http.StatusAccepted)
		},
	} {
		t.Run(name, func(t *testing.T) {
			wire := genericGroupWire{newVolumePolicyWireFixture(t)}
			group, volume := wire.unplaced(t)

			remove(t, wire, group, volume)
			wire.member(t, http.MethodGet, "/volumes/"+volume, "", http.StatusNotFound)
			wire.volume(t, `{"volume":{"size":1,"volume_type":"__DEFAULT__"}}`)

			assert.Equal(t, 1, gigabytesInUse(t, wire, "volumes___DEFAULT__"))
		})
	}
}
