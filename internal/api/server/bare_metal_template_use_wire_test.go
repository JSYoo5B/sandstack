package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBareMetalDeploymentAppliesTemplates(t *testing.T) {
	for name, given := range map[string]struct {
		step, state string
		lastError   any
	}{
		"step that the driver lacks": {`{"interface":"raid","step":"build","args":{},"priority":10}`, "active", nil},
		"deployment turned off": {
			`{"interface":"deploy","step":"deploy","args":{},"priority":0}`, "deploy failed",
			"No deploy steps returned by the driver",
		},
	} {
		t.Run(name, func(t *testing.T) {
			wire := newBareMetalWire(t)
			wire.create("/deploy_templates", `{"name":"CUSTOM_T","steps":[`+given.step+`]}`)
			node := wire.availableNode("")
			wire.send(http.MethodPut, "/nodes/"+node+"/traits/CUSTOM_T", "", http.StatusNoContent)
			wire.send(http.MethodPatch, "/nodes/"+node,
				`[{"op":"add","path":"/instance_info/traits","value":["CUSTOM_T"]}]`, http.StatusOK)

			wire.provision(node, "active")

			states := wire.states(node)
			assert.Equal(t, given.state, states["provision_state"])
			assert.Equal(t, given.lastError, states["last_error"])
		})
	}
}

func TestBareMetalServiceWithARunbook(t *testing.T) {
	wire := newBareMetalWire(t)
	wire.create("/runbooks", `{"name":"CUSTOM_S","disable_ramdisk":true,"steps":[
		{"interface":"bios","step":"factory_reset","args":{"password":"open-sesame"},"order":1}]}`)
	node := wire.availableNode("")
	wire.provision(node, "active")
	wire.send(http.MethodPut, "/nodes/"+node+"/traits/CUSTOM_S", "", http.StatusNoContent)
	wire.send(http.MethodPut, "/runbooks/CUSTOM_S/traits/CUSTOM_S", "", http.StatusNoContent)
	path, service := "/nodes/"+node+"/states/provision", `{"target":"service","runbook":"CUSTOM_S"}`

	early := wire.at("1.107").refused(http.MethodPut, path, service, http.StatusNotAcceptable)
	wire.send(http.MethodPut, path, service, http.StatusAccepted)

	states := wire.states(node)
	shown, _ := wire.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
	events := wire.list("/nodes/"+node+"/history?detail=true", "history")
	assert.Contains(t, early, "disable_ramdisk")
	assert.Equal(t, "service failed", states["provision_state"])
	assert.Contains(t, states["last_error"], "node does not support this service step")
	assert.NotContains(t, fmt.Sprint(states, shown, events), "open-sesame")
}

func TestBareMetalRunbookNamesHaveALogicalForm(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.provision(node, "manage")

	traits := wire.refused(http.MethodGet, "/runbooks/a%20b/traits", "", http.StatusBadRequest)
	provision := wire.refused(http.MethodPut, "/nodes/"+node+"/states/provision",
		`{"target":"clean","runbook":"a b"}`, http.StatusBadRequest)

	assert.Equal(t, "Expected a logical name or UUID but received a b.", traits)
	assert.Equal(t, traits, provision)
}

func TestBareMetalInspectionRulePatchesOfUUIDAndPhase(t *testing.T) {
	wire := newBareMetalWire(t)
	path := "/inspection_rules/" + wire.create("/inspection_rules", inspectionRule)["uuid"].(string)

	moved := wire.refused(http.MethodPatch, path,
		`[{"op":"replace","path":"/uuid","value":"`+unknownUUID+`"}]`, http.StatusNotFound)
	cleared, _ := wire.send(http.MethodPatch, path, `[{"op":"remove","path":"/phase"}]`, http.StatusOK)

	assert.Equal(t, "Rule "+unknownUUID+" could not be found.", moved)
	assert.Contains(t, cleared, "phase")
	assert.Nil(t, cleared["phase"])
}

func TestBareMetalLesseeVolumes(t *testing.T) {
	system := newBareMetalWire(t)
	project := fixtureProjectOf(t, system.instance)
	node := system.createNode(`{"driver":"fake-hardware"}`)
	system.send(http.MethodPatch, "/nodes/"+node,
		`[{"op":"add","path":"/lessee","value":"`+project+`"}]`, http.StatusOK)
	system.provision(node, "manage")
	system.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power off"}`, http.StatusAccepted)
	manager := system.as(computeRoleToken(t, system.instance, project, "manager"))
	member := system.as(computeRoleToken(t, system.instance, project, "member"))
	stranger := system.as(issueAdminToken(t, system.instance, "").ID)
	body := `{"node_uuid":"` + node + `","type":"iqn","connector_id":"iqn.1"}`
	note := `[{"op":"add","path":"/extra/note","value":"x"}]`

	path := "/volume/connectors/" + manager.create("/volume/connectors", body)["uuid"].(string)
	member.send(http.MethodGet, path, "", http.StatusOK)
	member.refused(http.MethodPost, "/volume/connectors", body, http.StatusForbidden)
	member.refused(http.MethodPatch, path, note, http.StatusForbidden)
	stranger.refused(http.MethodPatch, path, note, http.StatusNotFound)
	noted, _ := manager.send(http.MethodPatch, path, note, http.StatusOK)
	manager.send(http.MethodDelete, path, "", http.StatusNoContent)

	assert.Equal(t, map[string]any{"note": "x"}, noted["extra"])
}
