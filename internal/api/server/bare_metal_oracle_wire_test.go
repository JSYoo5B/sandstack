package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBareMetalRefusesWhatIronicsAPITestsRefuse keeps the refusals that a
// comparison with the tests of Ironic's controllers found missing.
//
// https://github.com/openstack/ironic/tree/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/tests/unit/api/controllers/v1
func TestBareMetalRefusesWhatIronicsAPITestsRefuse(t *testing.T) {
	wire := newBareMetalWire(t)
	node := "/nodes/" + wire.createNode(`{"driver":"fake-hardware","name":"oracle"}`)
	port, _ := wire.send(http.MethodPost, "/ports", `{"node_uuid":"`+node[len("/nodes/"):]+`",
		"address":"52:54:00:00:00:01","local_link_connection":{"switch_id":"0a:1b:2c:3d:4e:5f","port_id":"1"}}`,
		http.StatusCreated)
	portPath := "/ports/" + port["uuid"].(string)

	for name, given := range map[string]struct {
		version, method, path, body string
		status                      int
		message                     string
	}{
		"unknown node filter": {
			"latest", "GET", "/nodes?traits=CUSTOM_TRAIT_1", "", 400, "Unexpected arguments: traits",
		},
		"unknown argument of a state change": {
			"latest", "PUT", node + "/states/power", `{"target":"power on","force":true}`, 400,
			"Unexpected arguments: force",
		},
		"BIOS fields before 1.74": {
			"1.73", "GET", node + "/bios?fields=name", "", 400, "('fields' was unexpected)",
		},
		"unknown BIOS field": {"1.74", "GET", node + "/bios?fields=color", "", 400, "'color' is not one of"},
		"BIOS fields with detail": {
			"1.74", "GET", node + "/bios?fields=name&detail=True", "", 400, "Can not specify ?detail=True and fields",
		},
		"firmware identity before 1.114": {
			"1.112", "GET", node + "/firmware?fields=component,vendor", "", 400, "Fields vendor are not allowed",
		},
		"port of a node without an identifier": {
			"1.1", "PATCH", node + "/ports", `[]`, 400, "Missing mandatory parameter: port_ident",
		},
		"traits before 1.37":         {"1.36", "GET", node + "/traits", "", 406, ""},
		"setting traits before 1.37": {"1.36", "PUT", node + "/traits", `{"traits":[]}`, 405, ""},
		"allocation of a node by identifier": {
			"latest", "GET", node + "/allocation/" + instanceOfOther, "", 405, "",
		},
		"network data without its members": {
			"1.66", "PATCH", node, `[{"op":"replace","path":"/network_data","value":{"cat":"meow"}}]`, 400,
			"Invalid network_data: 'links' is a required property",
		},
		"enrollment with unknown network data": {
			"1.66", "POST", "/nodes", `{"driver":"fake-hardware","network_data":{"cat":"meow"}}`, 400,
			"is not valid under any of the given schemas",
		},
		"part of a link before 1.19": {
			"1.18", "PATCH", portPath, `[{"op":"remove","path":"/local_link_connection/switch_id"}]`, 406, "",
		},
		"network type of a link before 1.64": {
			"1.63", "PATCH", portPath, `[{"op":"add","path":"/local_link_connection/network_type","value":"unmanaged"}]`,
			406, "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, data := request(t, wire.instance, given.method, "/baremetal/v1"+given.path, given.body,
				map[string]string{
					"X-Auth-Token": wire.token, "X-OpenStack-Ironic-API-Version": given.version,
					"Content-Type": "application/json",
				})

			assert.Equal(t, given.status, status)
			assert.Contains(t, string(data), given.message)
		})
	}
}

func TestBareMetalReadsFieldListsLikeIronic(t *testing.T) {
	wire := newBareMetalWire(t)
	node := "/nodes/" + wire.createNode(`{"driver":"fake-hardware","extra":{"rack":"1"}}`)

	t.Run("repeated argument", func(t *testing.T) {
		wire.t = t
		view, _ := wire.send(http.MethodGet, node+"?fields=extra&fields=instance_info", "", http.StatusOK)

		assert.Contains(t, view, "extra")
		assert.Contains(t, view, "instance_info")
		assert.NotContains(t, view, "uuid")
	})
	t.Run("empty entry", func(t *testing.T) {
		wire.t = t
		view, _ := wire.send(http.MethodGet, node+"?fields=extra,", "", http.StatusOK)

		assert.Contains(t, view, "extra")
		assert.NotContains(t, view, "uuid")
	})
}

func TestBareMetalShowsPortLinksToOtherMicroversions(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	link := func(address, link, version string) any {
		port, _ := wire.at("1.104").send(http.MethodPost, "/ports", `{"node_uuid":"`+node+`","address":"`+address+
			`","local_link_connection":`+link+`}`, http.StatusCreated)
		view, _ := wire.at(version).send(http.MethodGet, "/ports/"+port["uuid"].(string), "", http.StatusOK)
		return view["local_link_connection"]
	}

	virtual := link("52:54:00:00:00:02",
		`{"port_id":"42","vtep-logical-switch":"logical","vtep-physical-switch":"physical"}`, "1.89")
	unmanaged := link("52:54:00:00:00:03", `{"network_type":"unmanaged"}`, "1.63")

	assert.Equal(t, map[string]any{}, virtual)
	assert.Equal(t, map[string]any{"network_type": "unmanaged"}, unmanaged)
}

// Ironic checks the microversion of "deploy", but not of "undeploy".
func TestBareMetalUndeploysAtEveryMicroversion(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	wire.provision(node, "active")

	wire.at("1.72").refused(http.MethodPut, "/nodes/"+node+"/states/provision", `{"target":"deploy"}`,
		http.StatusNotAcceptable)
	wire.at("1.1").provision(node, "undeploy")

	assert.Equal(t, "available", wire.states(node)["provision_state"])
}

func TestBareMetalConsoleIsTurnedOnAndOff(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	console := "/nodes/" + node + "/states/console"

	_, headers := wire.send(http.MethodPut, console, `{"enabled":"true"}`, http.StatusAccepted)
	enabled, _ := wire.send(http.MethodGet, console, "", http.StatusOK)
	states := wire.states(node)
	missing := wire.refused(http.MethodPut, console, `{}`, http.StatusBadRequest)
	wire.send(http.MethodPut, console, `{"enabled":false}`, http.StatusAccepted)
	disabled, _ := wire.send(http.MethodGet, console, "", http.StatusOK)

	assert.Contains(t, headers.Get("Location"), "/v1"+console)
	assert.Equal(t, map[string]any{"console_enabled": true, "console_info": map[string]any{}}, enabled)
	assert.Equal(t, true, states["console_enabled"])
	assert.Contains(t, missing, "Missing mandatory parameter: enabled")
	assert.Equal(t, map[string]any{"console_enabled": false, "console_info": nil}, disabled)

	require.Equal(t, http.StatusNoContent, wire.control(http.MethodPut, "/hold-operations"))
	wire.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power on"}`, http.StatusAccepted)
	locked := wire.refused(http.MethodPut, console, `{"enabled":true}`, http.StatusConflict)
	assert.Contains(t, locked, "is locked by host")
}
