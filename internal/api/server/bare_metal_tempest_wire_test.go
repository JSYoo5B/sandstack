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

// Pecan finds a controller below the nodes by its name, wherever that is in the
// path, and hands it the other parts in their order.
//
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/rest.py#L203-L305
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/args.py#L375-L379
func TestBareMetalNestedPathsFollowPecan(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.createNode(`{"driver":"fake-hardware","name":"console"}`)

	for _, path := range []string{
		"/nodes/" + node + "/states/console", "/nodes/states/console/" + node, "/nodes/states/" + node + "/console",
	} {
		console, _ := wire.send(http.MethodGet, path, "", http.StatusOK)
		assert.Equal(t, map[string]any{"console_enabled": false, "console_info": nil}, console, path)
	}
	for _, path := range []string{"/nodes/states/" + node, "/nodes/console/states"} {
		states, _ := wire.send(http.MethodGet, path, "", http.StatusOK)
		assert.Equal(t, "enroll", states["provision_state"], path)
	}
	for _, path := range []string{
		"/nodes/management/boot_device/" + node, "/nodes/management/boot_device/" + node + "/supported",
	} {
		wire.send(http.MethodGet, path, "", http.StatusOK)
	}
	wire.send(http.MethodPut, "/nodes/states/power/"+node, `{"target":"power on"}`, http.StatusAccepted)
	wire.send(http.MethodPut, "/nodes/maintenance/"+node, `{"reason":"r"}`, http.StatusAccepted)

	shown, _ := wire.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
	assert.Equal(t, "power on", shown["power_state"])
	assert.Equal(t, true, shown["maintenance"])
	for _, path := range []string{"/nodes/states", "/nodes/states/console"} {
		assert.Contains(t, wire.refused(http.MethodGet, path, "", http.StatusBadRequest),
			"Missing mandatory parameter: node_ident", path)
	}
	for _, path := range []string{"/nodes/maintenance/" + node + "/why", "/nodes/" + node + "/why/maintenance"} {
		wire.send(http.MethodDelete, "/nodes/"+node+"/maintenance", "", http.StatusAccepted)
		wire.send(http.MethodPut, path, "", http.StatusAccepted)
		shown, _ = wire.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
		assert.Equal(t, "why", shown["maintenance_reason"], path)
	}
	for _, trait := range []string{"states", "management"} {
		assert.Contains(t, wire.refused(http.MethodPut, "/nodes/"+node+"/traits/"+trait, "", http.StatusBadRequest),
			"Schema error for trait", trait)
	}
	for _, path := range []string{"/management", "/management/unknown"} {
		wire.refused(http.MethodGet, "/nodes/"+node+path, "", http.StatusMethodNotAllowed)
	}
	wire.refused(http.MethodPatch, "/nodes/states", `[]`, http.StatusMethodNotAllowed)
	wire.refused(http.MethodPut, "/nodes/"+node+"/states/target_raid_config", `{"target":{}}`,
		http.StatusMethodNotAllowed)
	wire.refused(http.MethodPut, "/nodes/states/"+node+"/power", `{"target":"power off"}`,
		http.StatusMethodNotAllowed)
}
