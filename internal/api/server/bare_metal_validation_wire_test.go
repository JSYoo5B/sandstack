package server_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/ironic/tree/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api
func TestBareMetalValidatesRequestsInIronicsOrder(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware","resource_class":"gold"}`)
	allocation, _ := wire.send("POST", "/allocations", `{"resource_class":"gold","uuid":""}`, 201)
	group, _ := wire.send("POST", "/portgroups", `{"node_uuid":"`+node+`","address":"52:54:00:00:00:11"}`, 201)
	allocationPath := "/allocations/" + allocation["uuid"].(string)
	groupPath := "/portgroups/" + group["uuid"].(string)
	port := `"node_uuid":"` + node + `","address":"52:54:00:00:00:12"`
	wire.send("PUT", "/nodes/"+node+"/states/provision", `{"target":"manage"}`, 202)
	template, _ := wire.send("POST", "/deploy_templates", `{"name":"CUSTOM_STEPS","steps":[`+
		`{"interface":"deploy","step":"s","args":{},"priority":1}]}`, 201)
	templatePath := "/deploy_templates/" + template["uuid"].(string)

	for name, given := range map[string]struct {
		method, path, body string
		status             int
		message            string
	}{
		"rule that is no object, with no argument to name": {
			"POST", "/inspection_rules", `null`, 400, "Schema error: None is not of type 'object'",
		},
		"allocation patch value before the patchable fields": {
			"PATCH", allocationPath, `[{"op":"replace","path":"/candidate_nodes","value":1.5}]`, 400,
			"Schema error: 1.5 is not of type 'string', 'object', 'null', 'integer', 'boolean'",
		},
		"allocation patch path without a slash": {
			"PATCH", allocationPath, `[{"op":"replace","path":"name","value":"a"}]`, 500, "list index out of range",
		},
		"allocation patch path that is only a slash": {
			"PATCH", allocationPath, `[{"op":"remove","path":"/"}]`, 400,
			"Cannot patch /. Only the following can be updated: name, extra",
		},
		"allocation patch path below no root": {
			"PATCH", allocationPath, `[{"op":"replace","path":"x/extra","value":1}]`, 400,
			"Reason: Location must start with /",
		},
		"allocation patch path with a bad escape": {
			"PATCH", allocationPath, `[{"op":"add","path":"/extra/~2","value":1}]`, 400,
			"Reason: Found invalid escape ~2",
		},
		"candidate node that is no string": {
			"POST", "/allocations", `{"resource_class":"gold","candidate_nodes":[1]}`, 400,
			"Schema error: 1 is not valid under any of the given schemas. Possible root cause: " +
				"1 is not of type 'string'",
		},
		"local link with an unknown member": {
			"POST", "/ports", `{` + port + `,"local_link_connection":{"a":1}}`, 400,
			"Possible root cause: Additional properties are not allowed ('a' was unexpected)",
		},
		"local link without a switch": {
			"POST", "/ports", `{` + port + `,"local_link_connection":{"port_id":"1"}}`, 400,
			"Possible root cause: 'switch_id' is a required property",
		},
		"network data that is no object": {
			"POST", "/nodes", `{"driver":"fake-hardware","network_data":1}`, 400,
			"Possible root cause: 1 is not of type 'null'",
		},
		"network data with an unknown member": {
			"POST", "/nodes", `{"driver":"fake-hardware","network_data":{"a":1}}`, 400,
			"Possible root cause: {'a': 1} is not of type 'null'",
		},
		"local link where one schema finds the deepest error": {
			"POST", "/ports", `{` + port + `,"local_link_connection":{"network_type":"managed"}}`, 400,
			"Schema error for local_link_connection: 'managed' is not one of ['unmanaged']",
		},
		"last of two bad candidate nodes": {
			"POST", "/allocations", `{"resource_class":"gold","candidate_nodes":[1,true]}`, 400,
			"Schema error: True is not valid under any of the given schemas",
		},
		"priority that is no number": {
			"POST", "/deploy_templates",
			`{"name":"CUSTOM_A","steps":[{"interface":"deploy","step":"s","args":{},"priority":null}]}`, 400,
			"Schema error for template: None is not valid under any of the given schemas. " +
				"Possible root cause: None is not of type 'integer'",
		},
		"negative order": {
			"POST", "/runbooks",
			`{"name":"CUSTOM_B","steps":[{"interface":"deploy","step":"s","order":-1}]}`, 400,
			"Schema error for runbook: -1 is less than the minimum of 0",
		},
		"last of two bad steps": {
			"PUT", "/nodes/" + node + "/states/provision",
			`{"target":"clean","clean_steps":[{"interface":"deploy","step":"s","order":null},` +
				`{"interface":"deploy","step":"s","order":"abc"}]}`, 400,
			"Invalid clean_steps: 'abc' does not match '^[0-9]+$'",
		},
		"patched step before the patched template": {
			"PATCH", templatePath, `[{"op":"replace","path":"/steps/0/priority","value":true}]`, 400,
			"Schema error for patch: True is not valid under any of the given schemas",
		},
		"two node names before a bad value": {
			"POST", "/ports", `{` + port + `,"node_ident":1}`, 400,
			"is valid under each of {'required': ['node_uuid']}",
		},
		"last of two bad members": {
			"POST", "/nodes", `{"driver":"fake-hardware","extra":1,"name":2}`, 400,
			"Schema error for node: 2 is not of type 'string', 'null'",
		},
		"bad member before a bad list item": {
			"POST", "/deploy_templates", `{"name":1,"steps":[1]}`, 400,
			"Schema error for template: 1 is not of type 'string'",
		},
		"empty list as a portgroup name": {
			"PATCH", groupPath, `[{"op":"replace","path":"/name","value":[]}]`, 400,
			"Schema error for patch: [] is not of type 'string', 'null'",
		},
		"unchecked portgroup marker": {"GET", "/portgroups?marker=x", "", 404, "Portgroup x could not be found."},
		"empty portgroup filters":    {"GET", "/portgroups?marker=&node=&address=", "", 200, "portgroups"},
		"unchecked allocation marker": {
			"GET", "/allocations?marker=x", "", 404, "Allocation x could not be found.",
		},
		"template marker that is no name": {
			"GET", "/deploy_templates?marker=a+b", "", 400, "Expected name for marker: a b",
		},
		"empty runbook marker":   {"GET", "/runbooks?marker=", "", 400, "Expected name for marker: "},
		"empty conductor marker": {"GET", "/conductors?marker=", "", 400, "Missing host in marker"},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, data := request(t, wire.instance, given.method, "/baremetal/v1"+given.path, given.body,
				map[string]string{
					"X-Auth-Token": wire.token, "X-OpenStack-Ironic-API-Version": "latest",
					"Content-Type": "application/json",
				})

			assert.Equal(t, given.status, status)
			assert.Contains(t, faultText(t, data), given.message)
		})
	}
}

func TestBareMetalRepeatsOnlySetNodeFiltersInTheNextLink(t *testing.T) {
	wire := newBareMetalWire(t)
	wire.createNode(`{"driver":"fake-hardware"}`)

	page, _ := wire.send("GET", "/nodes?limit=1&maintenance=false&retired=false&detail=false", "", 200)

	assert.Contains(t, page["next"], "detail=False")
	assert.NotContains(t, page["next"], "maintenance=")
	assert.NotContains(t, page["next"], "retired=")
}

func faultText(t *testing.T, data []byte) string {
	t.Helper()
	var body struct {
		Message string `json:"error_message"`
	}
	require.NoError(t, json.Unmarshal(data, &body))
	if body.Message == "" {
		return string(data)
	}
	var fault struct {
		Text string `json:"faultstring"`
	}
	require.NoError(t, json.Unmarshal([]byte(body.Message), &fault))
	return fault.Text
}
