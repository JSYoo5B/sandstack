package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBareMetalDetachesTheDeviceInThePath(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)

	wire.send(http.MethodDelete, "/nodes/"+node+"/vmedia/cdrom", "", http.StatusNoContent)
	failure := wire.states(node)["last_error"]
	unknown := wire.refused(http.MethodDelete, "/nodes/"+node+"/vmedia/tape", "", http.StatusBadRequest)

	assert.Contains(t, failure, "Could not detach device(s) ['cdrom'] from node "+node)
	assert.Contains(t, unknown, "Invalid device type(s) tape")
}

func TestBareMetalAcceptsRepeatedListArguments(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)

	wire.send(http.MethodDelete, "/nodes/"+node+"/vmedia?device_types=cdrom&device_types=disk", "",
		http.StatusNoContent)

	assert.Contains(t, wire.states(node)["last_error"], "Could not detach device(s) ['cdrom', 'disk'] from node "+node)
}

func TestBareMetalIgnoresEmptyListItems(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.create("/portgroups", `{"node_uuid":"`+node+`"}`)
	wire.create("/ports", `{"node_uuid":"`+node+`","address":"0a:00:00:00:00:01"}`)

	groups := wire.list("/portgroups?shard=&conductor_groups=&node="+node, "portgroups")
	ports := wire.list("/ports?shard=&conductor_groups=&node="+node, "ports")
	nodes := wire.list("/nodes?shard=", "nodes")
	named := wire.list("/portgroups?fields=uuid,", "portgroups")
	bare, _ := wire.send(http.MethodGet, "/portgroups?fields=&limit=1", "", http.StatusOK)

	assert.Len(t, groups, 1)
	assert.Len(t, ports, 1)
	assert.Empty(t, nodes)
	assert.Len(t, named, 1)
	assert.NotContains(t, bare["next"], "fields=")
}

func TestBareMetalNamesTheOccupiedChassis(t *testing.T) {
	wire := newBareMetalWire(t)
	chassis := wire.create("/chassis", `{}`)["uuid"].(string)
	wire.createNode(`{"driver":"fake-hardware","chassis_uuid":"` + chassis + `"}`)

	occupied := wire.refused(http.MethodDelete, "/chassis/"+chassis, "", http.StatusBadRequest)

	assert.Equal(t, "Cannot complete the requested action because chassis "+chassis+" contains nodes.", occupied)
}

func TestBareMetalNestedListsRefuseChangesWithoutAnIdentifier(t *testing.T) {
	wire := newBareMetalWire(t)
	chassis := wire.create("/chassis", `{}`)["uuid"].(string)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	group := wire.create("/portgroups", `{"node_uuid":"`+node+`"}`)["uuid"].(string)
	const patch = `[{"op":"add","path":"/extra/foo","value":"bar"}]`
	const missing = "Missing mandatory parameter: "
	for _, refusal := range []struct{ method, path, body, message string }{
		{http.MethodPost, "/chassis/nodes", `{"driver":"fake-hardware"}`, "Malformed request URI."},
		{http.MethodPatch, "/chassis/nodes", patch, missing + "node_ident"},
		{http.MethodDelete, "/chassis/nodes", "", missing + "node_ident"},
		{http.MethodPatch, "/chassis/" + chassis + "/nodes", patch, missing + "node_ident"},
		{http.MethodDelete, "/chassis/" + chassis + "/nodes", "", missing + "node_ident"},
		{http.MethodPatch, "/nodes/" + node + "/ports", patch, missing + "port_ident"},
		{http.MethodDelete, "/nodes/" + node + "/ports", "", missing + "port_uuid"},
		{http.MethodPatch, "/portgroups/" + group + "/ports", patch, missing + "port_ident"},
		{http.MethodDelete, "/portgroups/" + group + "/ports", "", missing + "port_uuid"},
	} {
		t.Run(refusal.method+" "+refusal.path, func(t *testing.T) {
			wire := wire
			wire.t = t

			message := wire.refused(refusal.method, refusal.path, refusal.body, http.StatusBadRequest)

			assert.Equal(t, refusal.message, message)
		})
	}
}
