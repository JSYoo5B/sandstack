package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L247-L261
func TestNovaSchedulerHintsWire(t *testing.T) {
	instance := startServer(t, "")
	token, _ := primaryComputeToken(t, instance)
	call := func(version, method, path, body string) []byte {
		t.Helper()
		status, _, response := computeVersionCall(t, instance, token, version, method, path, body)
		require.Contains(t, []int{http.StatusOK, http.StatusAccepted, http.StatusNoContent}, status, "%s", response)
		return response
	}
	createdID := func(body []byte) string {
		var id string
		require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &id))
		return id
	}
	requireHints := func(expected string, response []byte) {
		t.Helper()
		server := decodeComputeObject(t, response, "server")
		require.Contains(t, server, "scheduler_hints", "%s", response)
		assert.JSONEq(t, expected, string(server["scheduler_hints"]))
	}
	var group struct {
		ServerGroup struct{ ID string } `json:"server_group"`
	}
	require.NoError(t, json.Unmarshal(
		call("2.64", http.MethodPost, "/os-server-groups", `{"server_group":{"name":"web","policy":"affinity"}}`),
		&group))
	server := `"server":{"name":"guest","imageRef":"` + fixtureImageID + `","flavorRef":"1","networks":"none"}`
	grouped := createdID(call("2.100", http.MethodPost, "/servers",
		`{`+server+`,"os:scheduler_hints":{"group":"`+group.ServerGroup.ID+`"}}`))
	plain := createdID(call("2.100", http.MethodPost, "/servers", `{`+server+`}`))
	hinted := `{"group":["` + group.ServerGroup.ID + `"]}`

	requireHints(hinted, call("2.100", http.MethodGet, "/servers/"+grouped, ""))
	requireHints(`{}`, call("2.100", http.MethodGet, "/servers/"+plain, ""))
	requireHints(`{}`, call("2.100", http.MethodGet, "/servers/"+fixtureServerID, ""))
	requireHints(hinted, call("2.100", http.MethodPut, "/servers/"+grouped, `{"server":{"name":"renamed"}}`))
	requireHints(hinted, call("2.100", http.MethodPost, "/servers/"+grouped+"/action",
		`{"rebuild":{"imageRef":"`+fixtureImageID+`"}}`))
	var listed struct {
		Servers []map[string]json.RawMessage `json:"servers"`
	}
	require.NoError(t, json.Unmarshal(call("2.100", http.MethodGet, "/servers/detail", ""), &listed))
	require.Len(t, listed.Servers, 3)
	for _, server := range listed.Servers {
		assert.Contains(t, server, "scheduler_hints")
	}
	assert.NotContains(t, string(call("2.99", http.MethodGet, "/servers/"+grouped, "")), "scheduler_hints")

	call("2.100", http.MethodDelete, "/os-server-groups/"+group.ServerGroup.ID, "")

	requireHints(`{}`, call("2.100", http.MethodGet, "/servers/"+grouped, ""))
}
