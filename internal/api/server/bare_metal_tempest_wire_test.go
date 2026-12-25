package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Ironic lets a node go while it is available, but keeps its volumes then.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/states.py#L255
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/manager.py#L2587-L2593
func TestBareMetalAvailableNodeKeepsItsVolumesWhileOn(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	target := wire.create("/volume/targets",
		`{"node_uuid":"`+node+`","volume_type":"iscsi","volume_id":"v-1","boot_index":0}`)
	connector := wire.create("/volume/connectors",
		`{"node_uuid":"`+node+`","type":"iqn","connector_id":"iqn.2017-07.org.openstack:01:d9a51732c3f"}`)
	paths := map[string]string{
		"target":    "/volume/targets/" + target["uuid"].(string),
		"connector": "/volume/connectors/" + connector["uuid"].(string),
	}
	wire.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power on"}`, http.StatusAccepted)

	for kind, path := range paths {
		refused := wire.refused(http.MethodDelete, path, "", http.StatusBadRequest)
		assert.Contains(t, refused, `The requested action "volume `+kind+` deletion" can not be performed on node`)
	}

	wire.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power off"}`, http.StatusAccepted)
	for _, path := range paths {
		wire.send(http.MethodDelete, path, "", http.StatusNoContent)
	}
}

// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/rest.py#L203-L242
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/rest.py#L342-L364
func TestBareMetalStatePathsFollowPecan(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)

	console, _ := wire.send(http.MethodGet, "/nodes/states/console/"+node, "", http.StatusOK)
	states, _ := wire.send(http.MethodGet, "/nodes/states/"+node, "", http.StatusOK)
	wire.refused(http.MethodPut, "/nodes/"+node+"/states/target_raid_config", `{"target":{}}`,
		http.StatusMethodNotAllowed)
	wire.refused(http.MethodGet, "/nodes/states", "", http.StatusNotFound)
	wire.refused(http.MethodGet, "/nodes/states/states", "", http.StatusNotFound)

	assert.Equal(t, map[string]any{"console_enabled": false, "console_info": nil}, console)
	assert.Equal(t, "enroll", states["provision_state"])
}
