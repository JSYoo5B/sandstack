package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unknownUUID = "0f9b1f3e-6a5d-4c55-9f0a-1d2e3c4b5a69"

func TestBareMetalVolumeLifecycle(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware","name":"store"}`)
	other := wire.createNode(`{"driver":"fake-hardware"}`)
	connector, headers := wire.send(http.MethodPost, "/volume/connectors",
		`{"node_uuid":"`+node+`","type":"iqn","connector_id":"iqn.2017-07.org.openstack:01:d9a51732c3f"}`,
		http.StatusCreated)
	target := wire.create("/volume/targets", `{"node_uuid":"`+node+`","volume_type":"iscsi","volume_id":"v-1",
		"boot_index":0,"properties":{"target_iqn":"iqn.foo","auth_password":"open-sesame"}}`)
	wire.create("/volume/targets", `{"node_uuid":"`+other+`","volume_type":"iscsi","volume_id":"v-2","boot_index":0}`)
	targetPath := "/volume/targets/" + target["uuid"].(string)

	shown, _ := wire.send(http.MethodGet, targetPath+"?fields=volume_id,boot_index", "", http.StatusOK)
	filtered := wire.list("/volume/targets?node=store&detail=true", "targets")
	below := wire.list("/nodes/"+node+"/volume/connectors", "connectors")
	first, _ := wire.send(http.MethodGet, "/volume/targets?limit=1", "", http.StatusOK)
	links, _ := wire.send(http.MethodGet, "/nodes/store/volume", "", http.StatusOK)
	wire.provision(node, "manage")
	wire.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power off"}`, http.StatusAccepted)
	updated, _ := wire.send(http.MethodPatch, targetPath,
		`[{"op":"replace","path":"/boot_index","value":3}]`, http.StatusOK)
	wire.send(http.MethodDelete, "/nodes/"+node, "", http.StatusNoContent)
	left := wire.list("/volume/targets", "targets")

	assert.True(t, strings.HasSuffix(headers.Get("Location"), "/v1/volume/connectors/"+connector["uuid"].(string)))
	assert.Equal(t, "v-1", shown["volume_id"])
	assert.EqualValues(t, 0, shown["boot_index"])
	require.Len(t, filtered, 1)
	assert.Equal(t, map[string]any{"target_iqn": "iqn.foo", "auth_password": "******"}, filtered[0]["properties"])
	require.Len(t, below, 1)
	assert.NotContains(t, below[0], "extra")
	assert.True(t, strings.Contains(first["next"].(string), "/v1/volume/targets?"), "%v", first["next"])
	assert.Contains(t, links, "connectors")
	assert.EqualValues(t, 3, updated["boot_index"])
	require.Len(t, left, 1)
	assert.Equal(t, "v-2", left[0]["volume_id"])
}

func TestBareMetalVolumesRefuseWhatIronicRefuses(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware","name":"store"}`)
	body := `{"node_uuid":"` + node + `","volume_type":"iscsi","volume_id":"v-1","boot_index":0}`
	target := wire.create("/volume/targets", body)
	path := "/volume/targets/" + target["uuid"].(string)
	wire.provision(node, "manage")
	wire.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power on"}`, http.StatusAccepted)

	for name, given := range map[string]struct {
		version, method, path, body string
		status                      int
		message                     string
	}{
		"before 1.32":        {"1.31", "GET", "/volume", "", 404, "The API is not supported for this version"},
		"unknown argument":   {"latest", "GET", "/volume/targets?type=iqn", "", 400, "Unexpected arguments: type"},
		"unknown field":      {"latest", "GET", "/volume/targets?fields=color", "", 400, "'color' is not one of"},
		"fields with detail": {"latest", "GET", "/volume/targets?fields=uuid&detail=true", "", 400, "Can't fetch a subset"},
		"unknown target":     {"latest", "GET", "/volume/targets/" + unknownUUID, "", 404, "could not be found"},
		"name for a target":  {"latest", "GET", "/volume/targets/disk", "", 400, "Expected UUID for target_uuid: disk"},
		"same boot index":    {"latest", "POST", "/volume/targets", body, 409, ""},
		"write below a node": {"latest", "POST", "/nodes/" + node + "/volume/targets", body, 400, "Malformed request URI."},
		"powered node":       {"latest", "PATCH", path, `[{"op":"replace","path":"/volume_id","value":"v"}]`, 400, "power on"},
		"list below a named node": {
			"latest", "GET", "/nodes/store/volume/targets", "", 404, "Node store could not be found.",
		},
		"no target on delete": {"latest", "DELETE", "/volume/targets", "", 400, "Missing mandatory parameter: target_uuid"},
		"unknown node": {
			"latest", "POST", "/volume/targets", strings.Replace(body, node, unknownUUID, 1), 400,
			"Invalid input for field/attribute node_uuid.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			scoped := wire.at(given.version)
			scoped.t = t

			message := scoped.refused(given.method, given.path, given.body, given.status)

			assert.Contains(t, message, given.message)
		})
	}
}

func TestBareMetalVolumesFollowTheNode(t *testing.T) {
	system := newBareMetalWire(t)
	project := system.as(issueAdminToken(t, system.instance, "").ID)
	hidden := system.createNode(`{"driver":"fake-hardware"}`)
	own := project.createNode(`{"driver":"fake-hardware"}`)
	body := func(node string) string {
		return `{"node_uuid":"` + node + `","type":"iqn","connector_id":"iqn.` + node + `"}`
	}
	concealed := system.create("/volume/connectors", body(hidden))
	visible := project.create("/volume/connectors", body(own))

	listed := project.list("/volume/connectors", "connectors")
	project.refused(http.MethodGet, "/volume/connectors/"+concealed["uuid"].(string), "", http.StatusNotFound)
	project.refused(http.MethodPost, "/volume/connectors", body(hidden), http.StatusForbidden)

	require.Len(t, listed, 1)
	assert.Equal(t, visible["uuid"], listed[0]["uuid"])
}

func TestBareMetalHeldNodeKeepsItsVolumes(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	target := wire.create("/volume/targets",
		`{"node_uuid":"`+node+`","volume_type":"iscsi","volume_id":"v-1","boot_index":0}`)
	path := "/volume/targets/" + target["uuid"].(string)
	light := "/nodes/" + node + "/management/indicators"
	require.Equal(t, http.StatusNoContent, wire.control(http.MethodPut, "/hold-operations"))
	wire.provision(node, "active")

	wire.refused(http.MethodPatch, path, `[{"op":"replace","path":"/boot_index","value":1}]`, http.StatusConflict)
	wire.refused(http.MethodDelete, path, "", http.StatusConflict)
	wire.refused(http.MethodGet, light+"/led@system", "", http.StatusConflict)
	lights := wire.list(light, "indicators")
	left := wire.list("/volume/targets", "targets")

	assert.Len(t, lights, 2)
	assert.Len(t, left, 1)
}

func TestBareMetalVolumePatchErrorsHideProperties(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	target := wire.create("/volume/targets", `{"node_uuid":"`+node+`","volume_type":"iscsi","volume_id":"v-1",
		"boot_index":0,"properties":{"auth_password":"open-sesame"}}`)

	message := wire.refused(http.MethodPatch, "/volume/targets/"+target["uuid"].(string),
		`[{"op":"remove","path":"/properties/missing"}]`, http.StatusBadRequest)

	assert.NotContains(t, message, "open-sesame")
}

func TestBareMetalIndicators(t *testing.T) {
	wire := newBareMetalWire(t)
	path := "/nodes/" + wire.createNode(`{"driver":"fake-hardware"}`) + "/management/indicators"

	listed := wire.list(path, "indicators")
	state, _ := wire.send(http.MethodGet, path+"/led@system", "", http.StatusOK)
	set := wire.refused(http.MethodPut, path+"/led@system", `{"state":"off"}`, http.StatusBadRequest)
	named := wire.refused(http.MethodPut, path+"/led@system/off", "", http.StatusBadRequest)
	component := wire.refused(http.MethodGet, path+"/led@fan", "", http.StatusBadRequest)
	malformed := wire.refused(http.MethodGet, path+"/led", "", http.StatusBadRequest)

	require.Len(t, listed, 2)
	assert.Equal(t, "led-0@chassis", listed[0]["name"])
	assert.Equal(t, true, listed[0]["readonly"])
	assert.Equal(t, map[string]any{"state": "on"}, state)
	assert.Contains(t, set, "does not support set_indicator_state")
	assert.Equal(t, set, named)
	assert.Equal(t, "Invalid component fan specified.", component)
	assert.Equal(t, `Malformed indicator name "led"`, malformed)
}
