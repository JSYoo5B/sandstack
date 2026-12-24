package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const inspectionRule = `{"description":"tag","priority":5,
	"conditions":[{"op":"!eq","args":{"values":["{node.driver}","x"]},"loop":["a"]}],
	"actions":[{"op":"set-attribute","args":["/extra/tag","yes"]}]}`

func TestBareMetalInspectionRuleLifecycle(t *testing.T) {
	wire := newBareMetalWire(t)

	created, headers := wire.send(http.MethodPost, "/inspection_rules", inspectionRule, http.StatusCreated)
	path := "/inspection_rules/" + created["uuid"].(string)
	listed := wire.list("/inspection_rules?phase=other", "inspection_rules")
	first, _ := wire.send(http.MethodGet, "/inspection_rules?limit=1", "", http.StatusOK)
	hidden, _ := wire.send(http.MethodPatch, path, `[{"op":"replace","path":"/sensitive","value":true}]`, http.StatusOK)
	exposed := wire.refused(http.MethodPatch, path,
		`[{"op":"replace","path":"/sensitive","value":false}]`, http.StatusBadRequest)
	reset, _ := wire.send(http.MethodPatch, path, `[{"op":"remove","path":"/priority"}]`, http.StatusOK)
	wire.send(http.MethodDelete, path, "", http.StatusNoContent)
	wire.refused(http.MethodGet, path, "", http.StatusNotFound)

	condition := created["conditions"].([]any)[0].(map[string]any)
	assert.Equal(t, "any", condition["multiple"])
	assert.Equal(t, "main", created["phase"])
	assert.EqualValues(t, 5, created["priority"])
	assert.Contains(t, headers.Get("Location"), "/v1"+path)
	require.Len(t, listed, 1, "Ironic ignores the phase")
	assert.NotContains(t, listed[0], "actions")
	assert.Contains(t, first["next"], "/v1/inspection?")
	assert.Nil(t, hidden["actions"])
	assert.Contains(t, exposed, "Inspection rules cannot have the sensitive flag unset.")
	assert.EqualValues(t, 0, reset["priority"])
}

func TestBareMetalInspectionRulesRefuseWhatIronicRefuses(t *testing.T) {
	wire := newBareMetalWire(t)
	action := func(text string) string { return `{"actions":[` + text + `]}` }

	for name, given := range map[string]struct {
		version, method, path, body string
		status                      int
		message                     string
	}{
		"before 1.96":     {"1.95", "GET", "/inspection_rules", "", 404, "does not allow inspection rules"},
		"new before 1.96": {"1.95", "POST", "/inspection_rules", inspectionRule, 405, "does not allow inspection rules"},
		"unknown operator": {
			"latest", "POST", "/inspection_rules", action(`{"op":"reboot","args":{}}`), 400, "'reboot' is not one of",
		},
		"no actions": {"latest", "POST", "/inspection_rules", `{"actions":[]}`, 400, "Schema error: "},
		"phase": {
			"latest", "POST", "/inspection_rules", `{"phase":"early","actions":[{"op":"fail","args":{"msg":"x"}}]}`, 400,
			"Invalid phase: early. Valid phases are: main",
		},
		"priority": {
			"latest", "POST", "/inspection_rules", `{"priority":10000,"actions":[{"op":"fail","args":{"msg":"x"}}]}`,
			400, "Priority must be between 0 and 9999 for user-defined rules.",
		},
		"named arguments": {
			"latest", "POST", "/inspection_rules", action(`{"op":"fail","args":{"text":"x"}}`), 400,
			"Invalid parameters for action operator fail: missing required argument(s): msg; unexpected argument(s): text",
		},
		"positional arguments": {
			"latest", "POST", "/inspection_rules", action(`{"op":"set-plugin-data","args":["a"]}`), 400,
			"Not enough arguments provided. Missing: plugin_data",
		},
		"no UUID": {"latest", "GET", "/inspection_rules/rule", "", 400, "'rule' is not a 'uuid'"},
	} {
		t.Run(name, func(t *testing.T) {
			scoped := wire.at(given.version)
			scoped.t = t

			message := scoped.refused(given.method, given.path, given.body, given.status)

			assert.Contains(t, message, given.message)
		})
	}
}
