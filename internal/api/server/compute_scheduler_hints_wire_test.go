package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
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

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L87-L151
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/request_spec.py#L325-L331
func TestNovaSchedulerHintValuesWire(t *testing.T) {
	instance := startServer(t, "")
	token, _ := primaryComputeToken(t, instance)
	server := `"server":{"name":"guest","imageRef":"` + fixtureImageID + `","flavorRef":"1","networks":"none"}`
	create := func(hints string) (int, []byte) {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, "2.100", http.MethodPost, "/servers",
			`{`+server+`,`+hints+`}`)
		return status, body
	}
	for name, test := range map[string]struct{ sent, stored string }{
		"wrapped scalars": {
			sent: `{"same_host":"anything","different_host":"` + fixtureServerID + `","cidr":"/24",` +
				`"build_near_host_ip":"192.0.2.1","query":"[]","target_cell":"a","custom":7,"ratio":1.5,"flag":true}`,
			stored: `{"same_host":["anything"],"different_host":["` + fixtureServerID + `"],"cidr":["/24"],` +
				`"build_near_host_ip":["192.0.2.1"],"query":["[]"],"target_cell":["a"],"custom":["7"],` +
				`"ratio":["1.5"],"flag":["True"]}`,
		},
		"lists": {
			sent:   `{"group":[],"different_cell":["a","b"],"custom":["x",2],"_nova_check_type":{}}`,
			stored: `{"group":[],"different_cell":["a","b"],"custom":["x","2"]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, body := create(`"os:scheduler_hints":` + test.sent)
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			var id string
			require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &id))

			status, _, shown := computeVersionCall(t, instance, token, "2.100", http.MethodGet, "/servers/"+id, "")

			require.Equal(t, http.StatusOK, status, "%s", shown)
			assert.JSONEq(t, test.stored, string(decodeComputeObject(t, shown, "server")["scheduler_hints"]))
		})
	}
	for hints, message := range map[string]string{
		`{"group":"web"}`: "Invalid input for field/attribute group. Value: web. " +
			"'web' is not valid under any of the given schemas",
		`{"group":5}`: "Invalid input for field/attribute group. Value: 5. " +
			"5 is not valid under any of the given schemas",
		`{"different_host":["x"]}`: "Invalid input for field/attribute different_host. Value: ['x']. " +
			"['x'] is not valid under any of the given schemas",
		`{"same_host":5}`: "Invalid input for field/attribute same_host. Value: 5. " +
			"5 is not of type 'string', 'array'",
		`{"cidr":"24"}`: "Invalid input for field/attribute cidr. Value: 24. " +
			"'24' does not match '^/[0-9a-f.:]+$'",
		`{"build_near_host_ip":"host"}`: "Invalid input for field/attribute build_near_host_ip. Value: host. " +
			"'host' is not valid under any of the given schemas",
	} {
		status, body := create(`"OS-SCH-HNT:scheduler_hints":` + hints)

		require.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.Equal(t, message, decodedString(t, decodeComputeObject(t, body, "badRequest")["message"]), "%s", hints)
	}
	for _, hints := range []string{`{"query":{}}`, `{"custom":null}`, `{"custom":[["x"]]}`} {
		status, body := create(`"os:scheduler_hints":` + hints)

		require.Equal(t, http.StatusInternalServerError, status, "%s", body)
		assert.Contains(t, decodedString(t, decodeComputeObject(t, body, "computeFault")["message"]),
			"<class 'ValueError'>", "%s", hints)
	}
}

func decodedString(t *testing.T, data json.RawMessage) string {
	t.Helper()
	var text string
	require.NoError(t, json.Unmarshal(data, &text))
	return text
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L139-L279
func TestGophercloudSendsSchedulerHints(t *testing.T) {
	instance := startServer(t, "")
	compute := newBootClients(t, instance).compute
	compute.Microversion = "2.100"
	created, err := servers.Create(t.Context(), compute, servers.CreateOpts{
		Name: "guest", ImageRef: fixtureImageID, FlavorRef: "1", Networks: "none",
	}, servers.SchedulerHintOpts{
		SameHost: []string{fixtureServerID}, DifferentHost: []string{fixtureServerID},
		Query: []any{">=", "$free_ram_mb", 1024},
	}).Extract()
	require.NoError(t, err)
	var shown struct {
		Hints map[string][]string `json:"scheduler_hints"`
	}

	err = servers.Get(t.Context(), compute, created.ID).ExtractIntoStructPtr(&shown, "server")

	require.NoError(t, err)
	assert.Equal(t, []string{fixtureServerID}, shown.Hints["same_host"])
	assert.Equal(t, []string{fixtureServerID}, shown.Hints["different_host"])
	require.Len(t, shown.Hints["query"], 1)
	assert.JSONEq(t, `[">=","$free_ram_mb",1024]`, shown.Hints["query"][0])
}
