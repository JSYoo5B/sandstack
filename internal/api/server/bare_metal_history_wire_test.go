package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func eventsOf(listed []map[string]any) []string {
	summary := make([]string, len(listed))
	for i, event := range listed {
		summary[i] = event["severity"].(string) + " " + event["event_type"].(string)
	}
	return summary
}

func TestBareMetalRecordsStepsInHistory(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	path := "/nodes/" + node + "/history"
	wire.provision(node, "active")

	records := wire.list(path+"?detail=true", "history")
	brief := wire.list(path, "history")
	page, _ := wire.send(http.MethodGet, path+"?limit=1", "", http.StatusOK)
	rest := wire.list(path+"?marker="+brief[0]["uuid"].(string), "history")
	shown, _ := wire.send(http.MethodGet, path+"/"+brief[0]["uuid"].(string), "", http.StatusOK)
	older, _ := wire.at("1.112").send(http.MethodGet, path+"/"+brief[0]["uuid"].(string), "", http.StatusOK)
	unknown := wire.refused(http.MethodGet, path+"/6d9f2f0e-0000-4000-8000-000000000001", "", http.StatusNotFound)
	wire.at("1.77").send(http.MethodGet, path, "", http.StatusNotFound)

	assert.Equal(t, []string{
		"INFO automated_cleaning_start", "INFO automated_cleaning_end", "INFO deployment_start", "INFO deployment_end",
	}, eventsOf(records))
	assert.Equal(t, "Starting automated cleaning with steps=[]", records[0]["event"])
	assert.Equal(t, "Deployment completed successfully with steps=[{'abortable': True, 'argsinfo': None, "+
		"'interface': 'deploy', 'priority': 100, 'step': 'deploy'}]", records[3]["event"])
	assert.Len(t, brief[0], 5)
	assert.Contains(t, page["next"], "/nodes/"+node+
		"/history?sort_key=created_at&sort_dir=asc&fields=uuid,created_at,severity,event&limit=1&marker=")
	assert.Len(t, rest, 3)
	assert.Equal(t, "cleaning", shown["state"])
	assert.Equal(t, "available", shown["target_provision_state"])
	assert.Equal(t, "sandstack", shown["conductor"])
	assert.NotNil(t, shown["user"])
	assert.Contains(t, shown, "project")
	assert.NotContains(t, older, "project")
	assert.NotContains(t, older, "state")
	assert.Equal(t, "Node history record 6d9f2f0e-0000-4000-8000-000000000001 could not be found.", unknown)
}

func TestBareMetalRecordsFailuresInHistory(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	path := "/nodes/" + node + "/history?detail=true"
	wire.control(http.MethodPut, "/hold-operations")
	wire.provision(node, "active")
	wire.control(http.MethodPut, "/nodes/"+node+"/fail-operation")
	wire.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power on"}`, http.StatusAccepted)
	wire.control(http.MethodPut, "/nodes/"+node+"/fail-operation")

	records := wire.list(path, "history")

	require.Len(t, records, 6)
	assert.Equal(t, []string{"INFO deployment_start", "ERROR deployment_end", "ERROR deploying", "ERROR UNKNOWN"},
		eventsOf(records[2:]))
	assert.True(t, strings.HasPrefix(records[3]["event"].(string), "Deployment aborted at step 'deploy' with steps="))
	assert.Equal(t, "Deploy step deploy.deploy failed: SandStack was told to fail the operation.",
		records[4]["event"])
	assert.Equal(t, "deploying", records[4]["state"])
	assert.Equal(t, wire.states(node)["last_error"], records[5]["event"])
}

func TestBareMetalHistoryNeedsTheOwner(t *testing.T) {
	system := newBareMetalWire(t)
	lessee := system.as(issueAdminToken(t, system.instance, "").ID)
	node := lessee.createNode(`{"driver":"fake-hardware"}`)
	project, _ := system.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)

	owned := lessee.list("/nodes/"+node+"/history", "history")
	system.send(http.MethodPatch, "/nodes/"+node, `[{"op":"remove","path":"/owner"},`+
		`{"op":"add","path":"/lessee","value":"`+project["owner"].(string)+`"}]`, http.StatusOK)
	leased := lessee.refused(http.MethodGet, "/nodes/"+node+"/history", "", http.StatusForbidden)

	assert.Empty(t, owned)
	assert.Contains(t, leased, "baremetal:node:history:get")
}

func TestBareMetalAdoptsNodes(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.provision(node, "manage")
	wire.control(http.MethodPut, "/hold-operations")
	wire.provision(node, "adopt")

	held := wire.states(node)
	failed := wire.control(http.MethodPut, "/nodes/"+node+"/fail-operation")
	failure := wire.states(node)
	records := wire.list("/nodes/"+node+"/history?detail=true", "history")
	wire.control(http.MethodDelete, "/hold-operations")
	wire.provision(node, "adopt")
	adopted := wire.states(node)

	assert.Equal(t, "adopting", held["provision_state"])
	assert.Equal(t, "active", held["target_provision_state"])
	assert.Equal(t, http.StatusNoContent, failed)
	assert.Equal(t, "adopt failed", failure["provision_state"])
	assert.Equal(t, "Error while attempting to adopt node "+node+": SandStack was told to fail the operation.",
		failure["last_error"])
	assert.Equal(t, []string{"ERROR adoption"}, eventsOf(records))
	assert.Equal(t, "active", adopted["provision_state"])
	assert.Nil(t, adopted["last_error"])
}

func TestBareMetalServiceRunsOnlyReservedSteps(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	path := "/nodes/" + node + "/states/provision"
	wire.provision(node, "active")

	missing := wire.refused(http.MethodPut, path, `{"target":"service"}`, http.StatusBadRequest)
	wire.send(http.MethodPut, path,
		`{"target":"service","service_steps":[{"interface":"power","step":"reboot"}]}`, http.StatusAccepted)
	serviced := wire.states(node)
	wire.send(http.MethodPut, path,
		`{"target":"service","service_steps":[{"interface":"bios","step":"factory_reset"}]}`, http.StatusAccepted)
	failed := wire.states(node)
	wire.provision(node, "abort")
	aborted := wire.states(node)

	assert.Contains(t, missing, "service_steps")
	assert.Equal(t, "active", serviced["provision_state"])
	assert.Nil(t, serviced["last_error"])
	assert.Equal(t, "service failed", failed["provision_state"])
	assert.Contains(t, failed["last_error"], "Cannot service node "+node+": node does not support this service step: ")
	assert.Equal(t, "active", aborted["provision_state"])
}

func TestBareMetalAllocationBackfillsAnActiveNode(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode(`,"resource_class":"gold"`)
	request := `{"node":"` + node + `","name":"job"}`

	early := wire.refused(http.MethodPost, "/allocations", request, http.StatusInternalServerError)
	wire.send(http.MethodDelete, "/allocations/job", "", http.StatusNoContent)
	wire.provision(node, "active")
	mismatch := wire.refused(http.MethodPost, "/allocations",
		`{"node":"`+node+`","name":"silver","resource_class":"silver"}`, http.StatusInternalServerError)
	allocation := wire.create("/allocations", request)
	reserved, _ := wire.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
	old := wire.at("1.57").refused(http.MethodPost, "/allocations", request, http.StatusBadRequest)

	assert.Contains(t, early, `Node must be in the "active" state, but the current state is "available"`)
	assert.Contains(t, mismatch, "Resource class gold does not match the requested resource class silver")
	assert.Equal(t, "active", allocation["state"])
	assert.Equal(t, "gold", allocation["resource_class"])
	assert.Equal(t, node, allocation["node_uuid"])
	assert.Equal(t, allocation["uuid"], reserved["instance_uuid"])
	assert.Equal(t, allocation["uuid"], reserved["allocation_uuid"])
	assert.Contains(t, old, "'node' was unexpected")
}

func TestBareMetalKeepsTheBootModeDuringATransition(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.provision(node, "manage")
	wire.control(http.MethodPut, "/hold-operations")
	wire.provision(node, "provide")
	wire.control(http.MethodPut, "/nodes/"+node+"/await-callback")
	state := wire.states(node)["provision_state"]

	mode := wire.refused(http.MethodPut, "/nodes/"+node+"/states/boot_mode", `{"target":"uefi"}`, http.StatusConflict)
	secure := wire.refused(http.MethodPut, "/nodes/"+node+"/states/secure_boot", `{"target":true}`,
		http.StatusConflict)

	assert.Equal(t, "clean wait", state)
	assert.Contains(t, mode, "Node is in %(state)s state.")
	assert.Equal(t, mode, secure)
	assert.Nil(t, wire.states(node)["last_error"])
}
