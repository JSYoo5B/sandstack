package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	templateStep = `{"interface":"deploy","step":"deploy","args":{"password":"open-sesame"},"priority":10}`
	runbookStep  = `{"interface":"bios","step":"factory_reset","args":{},"order":1}`
)

func TestBareMetalDeployTemplateLifecycle(t *testing.T) {
	wire := newBareMetalWire(t)

	created, headers := wire.send(http.MethodPost, "/deploy_templates",
		`{"name":"CUSTOM_RAID","steps":[`+templateStep+`]}`, http.StatusCreated)
	listed := wire.list("/deploy_templates", "deploy_templates")
	renamed, _ := wire.send(http.MethodPatch, "/deploy_templates/CUSTOM_RAID",
		`[{"op":"replace","path":"/name","value":"CUSTOM_DISKS"}]`, http.StatusOK)
	wire.refused(http.MethodGet, "/deploy_templates/CUSTOM_RAID", "", http.StatusNotFound)
	duplicate := wire.refused(http.MethodPost, "/deploy_templates",
		`{"name":"CUSTOM_DISKS","steps":[`+templateStep+`]}`, http.StatusConflict)
	wire.send(http.MethodDelete, "/deploy_templates/CUSTOM_DISKS", "", http.StatusNoContent)
	left := wire.list("/deploy_templates", "deploy_templates")

	step := created["steps"].([]any)[0].(map[string]any)
	assert.Equal(t, map[string]any{"password": "******"}, step["args"])
	assert.Contains(t, headers.Get("Location"), "/v1/deploy_templates/"+created["uuid"].(string))
	require.Len(t, listed, 1)
	assert.NotContains(t, listed[0], "steps")
	assert.Equal(t, created["uuid"], renamed["uuid"])
	assert.Contains(t, duplicate, "CUSTOM_DISKS")
	assert.Empty(t, left)
}

func TestBareMetalStepResourcesRefuseWhatIronicRefuses(t *testing.T) {
	wire := newBareMetalWire(t)
	template := `{"name":"CUSTOM_T","steps":[` + templateStep + `]}`

	for name, given := range map[string]struct {
		version, method, path, body string
		status                      int
		message                     string
	}{
		"templates before 1.55":        {"1.54", "GET", "/deploy_templates", "", 404, "does not allow deploy templates"},
		"new template before 1.55":     {"1.54", "POST", "/deploy_templates", template, 405, "does not allow deploy templates"},
		"unknown template argument":    {"latest", "GET", "/deploy_templates?name=x", "", 400, "Unexpected arguments: name"},
		"template that is not a trait": {"latest", "POST", "/deploy_templates", `{"name":"raid","steps":[` + templateStep + `]}`, 400, ""},
		"template without steps":       {"latest", "POST", "/deploy_templates", `{"name":"CUSTOM_T","steps":[]}`, 400, ""},
		"repeated step": {
			"latest", "POST", "/deploy_templates",
			`{"name":"CUSTOM_T","steps":[` + templateStep + `,` + templateStep + `]}`, 400, "",
		},
		"runbook traits before 1.112": {"1.111", "GET", "/runbooks/CUSTOM_R/traits", "", 404, ""},
		"query beside a new runbook": {
			"latest", "POST", "/runbooks?detail=true", `{"name":"CUSTOM_R","steps":[` + runbookStep + `]}`, 400, "",
		},
		"unknown runbook": {"latest", "GET", "/runbooks/CUSTOM_R", "", 404, "Runbook CUSTOM_R could not be found."},
	} {
		t.Run(name, func(t *testing.T) {
			scoped := wire.at(given.version)
			scoped.t = t

			message := scoped.refused(given.method, given.path, given.body, given.status)

			assert.Contains(t, message, given.message)
		})
	}
}

func TestBareMetalRunbookOwnersAndPublicOnes(t *testing.T) {
	system := newBareMetalWire(t)
	project := system.as(issueAdminToken(t, system.instance, "").ID)
	body := func(name, more string) string {
		return `{"name":"` + name + `","steps":[` + runbookStep + `]` + more + `}`
	}
	system.create("/runbooks", body("CUSTOM_HIDDEN", ""))
	system.create("/runbooks", body("CUSTOM_PUBLIC", `,"public":true`))

	own := project.create("/runbooks", body("CUSTOM_OWN", ""))
	project.refused(http.MethodPost, "/runbooks", body("CUSTOM_X", `,"public":true`), http.StatusBadRequest)
	project.refused(http.MethodGet, "/runbooks/CUSTOM_HIDDEN", "", http.StatusForbidden)
	project.send(http.MethodGet, "/runbooks/CUSTOM_PUBLIC", "", http.StatusOK)
	project.refused(http.MethodDelete, "/runbooks/CUSTOM_PUBLIC", "", http.StatusForbidden)
	seen := project.list("/runbooks", "runbooks")
	all := system.list("/runbooks", "runbooks")
	publish := `[{"op":"replace","path":"/public","value":true}]`
	project.refused(http.MethodPatch, "/runbooks/CUSTOM_OWN", publish, http.StatusForbidden)
	published, _ := system.send(http.MethodPatch, "/runbooks/CUSTOM_OWN", publish, http.StatusOK)
	ownedPublic := system.refused(http.MethodPatch, "/runbooks/CUSTOM_OWN",
		`[{"op":"add","path":"/owner","value":"p"}]`, http.StatusBadRequest)

	assert.NotNil(t, own["owner"])
	assert.Nil(t, published["owner"], "a public runbook has no owner")
	assert.Contains(t, ownedPublic, "There cannot be an owner for a public runbook")
	assert.Len(t, seen, 2)
	assert.Len(t, all, 3)
}

func TestBareMetalRunbookRunsItsStepsOnApprovedNodes(t *testing.T) {
	wire := newBareMetalWire(t)
	wire.create("/runbooks", `{"name":"CUSTOM_ERASE","steps":[`+runbookStep+`]}`)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	provision := "/nodes/" + node + "/states/provision"
	wire.provision(node, "manage")
	clean := `{"target":"clean","runbook":"CUSTOM_ERASE"}`

	noTraits := wire.refused(http.MethodPut, provision, clean, http.StatusBadRequest)
	wire.send(http.MethodPut, "/runbooks/CUSTOM_ERASE/traits/CUSTOM_DISK", "", http.StatusNoContent)
	unapproved := wire.refused(http.MethodPut, provision, clean, http.StatusBadRequest)
	wire.send(http.MethodPut, "/nodes/"+node+"/traits/CUSTOM_DISK", "", http.StatusNoContent)
	both := wire.refused(http.MethodPut, provision, `{"target":"clean","runbook":"CUSTOM_ERASE",
		"clean_steps":[{"interface":"deploy","step":"erase_devices"}]}`, http.StatusBadRequest)
	wire.at("1.91").send(http.MethodPut, provision, clean, http.StatusNotAcceptable)
	wire.send(http.MethodPut, provision, clean, http.StatusAccepted)
	cleaned := wire.states(node)
	traits, _ := wire.send(http.MethodGet, "/runbooks/CUSTOM_ERASE/traits", "", http.StatusOK)

	assert.Contains(t, noTraits, "has no traits configured")
	assert.Contains(t, unapproved, "has not been approved for use on this node")
	assert.Contains(t, both, "but not both")
	assert.Equal(t, "manageable", cleaned["provision_state"])
	assert.Nil(t, cleaned["last_error"])
	assert.Equal(t, []any{"CUSTOM_DISK"}, traits["traits"])
}
