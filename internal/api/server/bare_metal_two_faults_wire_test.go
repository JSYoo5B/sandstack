package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/validation/validators.py
func TestBareMetalReportsTheFaultThatJSONSchemaDoesOfTwo(t *testing.T) {
	step := `{"interface":"deploy","step":"s","args":{},"priority":1`
	for name, given := range map[string]struct{ path, body, message string }{
		"member before unknown member": {
			"/allocations", `{"bogus":1,"resource_class":7}`, "Schema error: 7 is not of type 'string', 'null'",
		},
		"rule member before missing member": {
			"/inspection_rules", `{"priority":[]}`, "Schema error: [] is not of type 'integer'",
		},
		"rule operator before arguments": {
			"/inspection_rules", `{"actions":[{"args":7,"op":7}]}`,
			"Schema error: 7 is not one of ['fail', 'log', 'set-attribute', 'extend-attribute', 'del-attribute', " +
				"'set-capability', 'unset-capability', 'add-trait', 'remove-trait', 'set-plugin-data', " +
				"'extend-plugin-data', 'unset-plugin-data', 'set-port-attribute', " +
				"'extend-port-attribute', 'del-port-attribute', 'api-call']",
		},
		"later step": {
			"/deploy_templates", `{"name":"CUSTOM_T","steps":[` + step + `,"z":1},` + step + `,"a":1}]}`,
			"Schema error for template: Additional properties are not allowed ('a' was unexpected)",
		},
		"step before member of a step": {
			"/deploy_templates",
			`{"name":"CUSTOM_T","steps":[` + step + `,"z":1},{"interface":7,"step":"s","args":{},"priority":1}]}`,
			"Schema error for template: Additional properties are not allowed ('z' was unexpected)",
		},
		"port body in request order": {
			"/ports", `{"node_uuid":"b","node_ident":"a","address":"c","extra":{"z":1,"b":[{"y":1,"c":2}]}}`,
			"Schema error for port: {'node_uuid': 'b', 'node_ident': 'a', 'address': 'c', " +
				"'extra': {'z': 1, 'b': [{'y': 1, 'c': 2}]}} is valid under each of " +
				"{'required': ['node_uuid']}, {'required': ['node_ident']}",
		},
		"member in request order": {
			"/allocations", `{"resource_class":{"z":1.0,"b":null,"z":true}}`,
			"Schema error: {'z': True, 'b': None} is not of type 'string', 'null'",
		},
		"priority of neither kind": {
			"/deploy_templates",
			`{"name":"CUSTOM_T","steps":[{"interface":"deploy","step":"s","args":{},"priority":[]}]}`,
			"Schema error for template: [] is not valid under any of the given schemas. " +
				"Possible root cause: [] is not of type 'integer'",
		},
	} {
		t.Run(name, func(t *testing.T) {
			wire := newBareMetalWire(t)

			message := wire.refused(http.MethodPost, given.path, given.body, http.StatusBadRequest)

			assert.Equal(t, given.message, message)
		})
	}
}
