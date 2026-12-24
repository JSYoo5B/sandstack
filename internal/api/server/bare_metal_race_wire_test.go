package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBareMetalOperationsRaceOnTheSameNodes sends verbs, power changes,
// updates, deletes and controls to the same nodes at once. Whatever the order,
// every answer is one that Ironic gives, and a node that survives is locked
// only while its work is unfinished.
func TestBareMetalOperationsRaceOnTheSameNodes(t *testing.T) {
	wire := newBareMetalWire(t)
	nodes := make([]string, 3)
	for i := range nodes {
		nodes[i] = wire.availableNode("")
	}
	type action struct{ method, path, body string }
	provision := func(target string) action {
		return action{http.MethodPut, "/states/provision", `{"target":"` + target + `"}`}
	}
	workers := [][]action{
		{provision("active"), provision("deleted"), provision("manage"), provision("provide"), provision("abort")},
		{
			provision("inspect"), provision("unhold"), provision("rebuild"),
			{http.MethodPut, "/states/provision", `{"target":"clean","clean_steps":[{"interface":"bios","step":"factory_reset"}]}`},
		},
		{
			{http.MethodPut, "/states/power", `{"target":"power on"}`},
			{http.MethodPut, "/states/power", `{"target":"rebooting"}`},
			{http.MethodPatch, "", `[{"op":"add","path":"/extra/k","value":"v"}]`},
			{http.MethodGet, "", ""},
		},
		{{"control", "/complete-operation", ""}, {"control", "/await-callback", ""}, {"control", "/fail-operation", ""}},
		{{"control", "/enter-hold", ""}, {"control", "/complete-operation", ""}},
		{{"hold", http.MethodPut, ""}, {http.MethodGet, "/states", ""}, {"hold", http.MethodDelete, ""}},
	}
	send := func(method, path, body string) (int, []byte) {
		status, _, data := request(t, wire.instance, method, bareMetalPath+path, body, map[string]string{
			"X-Auth-Token": wire.token, "X-OpenStack-Ironic-API-Version": "latest", "Content-Type": "application/json",
		})
		return status, data
	}

	var group sync.WaitGroup
	for _, actions := range workers {
		group.Go(func() {
			for round := range 60 {
				node, act := nodes[round%len(nodes)], actions[round%len(actions)]
				var status int
				switch act.method {
				case "control":
					status = wire.control(http.MethodPut, "/nodes/"+node+act.path)
				case "hold":
					status = wire.control(act.path, "/hold-operations")
				default:
					status, _ = send(act.method, "/nodes/"+node+act.path, act.body)
				}
				assert.Contains(t, []int{200, 202, 204, 400, 404, 409}, status, "%v", act)
			}
		})
	}
	// The first node is deleted while the others still work on it.
	group.Go(func() {
		for range 40 {
			status, _ := send(http.MethodDelete, "/nodes/"+nodes[0], "")
			assert.Contains(t, []int{204, 404, 409}, status)
		}
	})
	group.Wait()

	wire.control(http.MethodDelete, "/hold-operations")
	for _, node := range nodes {
		wire.control(http.MethodPut, "/nodes/"+node+"/complete-operation")
		status, data := send(http.MethodGet, "/nodes/"+node, "")
		if status == http.StatusNotFound {
			continue
		}
		require.Equal(t, http.StatusOK, status)
		var view map[string]any
		require.NoError(t, json.Unmarshal(data, &view))
		assert.Nil(t, view["reservation"])
		assert.False(t, strings.HasSuffix(fmt.Sprint(view["provision_state"]), "ing"), view["provision_state"])
	}
}

// TestBareMetalResetRacesWithOperations resets the service while verbs and
// controls still run, and then expects the new state to work.
func TestBareMetalResetRacesWithOperations(t *testing.T) {
	wire := newBareMetalWire(t)
	nodes := []string{wire.availableNode(""), wire.availableNode("")}
	wire.control(http.MethodPut, "/hold-operations")

	var group sync.WaitGroup
	for _, node := range nodes {
		for _, target := range []string{"active", "deleted", "manage"} {
			group.Go(func() {
				for range 20 {
					status, _, _ := request(t, wire.instance, http.MethodPut,
						bareMetalPath+"/nodes/"+node+"/states/provision", `{"target":"`+target+`"}`, map[string]string{
							"X-Auth-Token": wire.token, "X-OpenStack-Ironic-API-Version": "latest",
							"Content-Type": "application/json",
						})
					// The reset also ends the token.
					assert.Contains(t, []int{202, 400, 401, 404, 409}, status)
					wire.control(http.MethodPut, "/nodes/"+node+"/complete-operation")
				}
			})
		}
	}
	group.Go(func() {
		status, _, _ := request(t, wire.instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
		assert.Less(t, status, http.StatusBadRequest)
	})
	group.Wait()

	fresh := wire.as(issueAdminToken(t, wire.instance, `{"scope":"system"}`).ID)
	listed, _ := fresh.send(http.MethodGet, "/nodes", "", http.StatusOK)
	node := fresh.availableNode("")

	assert.Empty(t, listed["nodes"])
	assert.Equal(t, "available", fresh.states(node)["provision_state"])
}
