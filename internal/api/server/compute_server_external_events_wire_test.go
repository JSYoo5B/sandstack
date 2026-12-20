package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const externalEventsPath = "/os-server-external-events"

func externalEventsCall(
	t *testing.T, instance *httptest.Server, token, version, body string,
) (int, http.Header, []byte) {
	t.Helper()
	return request(t, instance, http.MethodPost, computePath+externalEventsPath, body,
		map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "compute " + version})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_external_events.py#L17-L71
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/validators.py#L111-L118
func TestNovaServerExternalEventsValidateByMicroversion(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	event := func(name string) string {
		return fmt.Sprintf(`{"events":[{"name":%q,"server_uuid":%q,"tag":"t"}]}`, name, fixtureServerID)
	}
	base := "['network-changed', 'network-vif-plugged', 'network-vif-unplugged', 'network-vif-deleted'"
	tests := []struct {
		name, version, body, message string
	}{
		{"volume-extended before 2.51", "2.50", event("volume-extended"),
			"Invalid input for field/attribute name. Value: volume-extended. 'volume-extended' is not one of " +
				base + "]"},
		{"power-update before 2.76", "2.75", event("power-update"),
			"Invalid input for field/attribute name. Value: power-update. 'power-update' is not one of " +
				base + ", 'volume-extended']"},
		{"accelerator-request-bound at 2.79", "2.79", event("accelerator-request-bound"),
			"Invalid input for field/attribute name. Value: accelerator-request-bound. " +
				"'accelerator-request-bound' is not one of " + base + ", 'volume-extended', 'power-update']"},
		{"empty events", "2.1", `{"events":[]}`,
			"Invalid input for field/attribute events. Value: []. [] should be non-empty"},
		{"server uuid format", "2.1", `{"events":[{"name":"network-changed","server_uuid":"abc"}]}`,
			"Invalid input for field/attribute server_uuid. Value: abc. 'abc' is not a 'uuid'"},
		{"unknown status", "2.1",
			`{"events":[{"name":"network-changed","server_uuid":"` + fixtureServerID + `","status":"done"}]}`,
			"Invalid input for field/attribute status. Value: done. 'done' is not one of " +
				"['failed', 'completed', 'in-progress']"},
		{"missing name", "2.1", `{"events":[{"server_uuid":"` + fixtureServerID + `"}]}`,
			"Invalid input for field/attribute 0. Value: {'server_uuid': '" + fixtureServerID +
				"'}. 'name' is a required property"},
		{"extra event field", "2.1",
			`{"events":[{"name":"network-changed","server_uuid":"` + fixtureServerID + `","code":200}]}`,
			"Invalid input for field/attribute 0. Value: {'name': 'network-changed', 'server_uuid': '" +
				fixtureServerID + "', 'code': 200}. Additional properties are not allowed ('code' was unexpected)"},
		{"missing events", "2.1", `{}`, "'events' is a required property"},
	}
	tests = append(tests, struct{ name, version, body, message string }{
		"volume-reimaged at 2.82", "2.82", event("volume-reimaged"),
		"Invalid input for field/attribute name. Value: volume-reimaged. 'volume-reimaged' is not one of " +
			base + ", 'volume-extended', 'power-update', 'accelerator-request-bound']",
	})
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := externalEventsCall(t, instance, admin, test.version, test.body)

			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
			assert.JSONEq(t, fmt.Sprintf(`{"badRequest":{"code":400,"message":%q}}`, test.message), string(body))
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_external_events.py#L23-L36
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/base.py#L119-L143
func TestNovaServerExternalEventsRequireServiceOrAdmin(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	body := `{"events":[{"name":"network-changed","server_uuid":"` + fixtureServerID + `"}]}`

	tokens := map[string]string{}
	for _, role := range []string{"reader", "member", "manager"} {
		tokens[role] = computeRoleToken(t, instance, projectID, role)
	}

	for role, token := range tokens {
		t.Run(role, func(t *testing.T) {
			status, headers, refused := externalEventsCall(t, instance, token, "2.1", body)

			requireNovaPolicyRefusal(t, "os_compute_api:os-server-external-events:create", status, headers, refused)
		})
	}
	t.Run("validation first", func(t *testing.T) {
		status, headers, refused := externalEventsCall(t, instance, tokens["reader"], "2.1", `{"events":[]}`)

		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, refused)
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_external_events.py#L98-L179
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1808-L1813
func TestNovaServerExternalEventsReportEachEvent(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	service := computeRoleToken(t, instance, projectID, "service")
	foreignService := imagePolicyToken(t, instance, tokenProjectID(t, authenticateSecond(t, instance)), "service")
	missing := "8a1e04b0-6d4c-4c4e-9b0e-2d1c3f6e5a7b"
	single := `{"events":[{"name":"network-changed","server_uuid":"` + fixtureServerID + `"}]}`

	foreignStatus, foreignHeaders, foreign := externalEventsCall(t, instance, foreignService, "2.1", single)
	serviceStatus, _, own := externalEventsCall(t, instance, service, "2.1", single)
	status, headers, body := externalEventsCall(t, instance, admin, "2.76", `{"events":[`+
		`{"server_uuid":"`+missing+`","name":"network-vif-plugged","status":"in-progress"},`+
		`{"name":"power-update","server_uuid":"`+fixtureServerID+`"},`+
		`{"status":"failed","name":"network-vif-unplugged","server_uuid":"`+fixtureServerID+`","tag":"port"},`+
		`{"name":"power-update","server_uuid":"`+fixtureServerID+`","tag":"POWER_OFF"}]}`)

	assert.Equal(t, http.StatusMultiStatus, foreignStatus)
	requireJSON(t, foreignHeaders)
	assert.Equal(t, `{"events":[{"name":"network-changed","server_uuid":"`+fixtureServerID+
		`","status":"failed","code":404}]}`, strings.TrimSpace(string(foreign)))
	assert.Equal(t, http.StatusOK, serviceStatus)
	assert.Equal(t, `{"events":[{"name":"network-changed","server_uuid":"`+fixtureServerID+
		`","status":"completed","code":200}]}`, strings.TrimSpace(string(own)))
	assert.Equal(t, http.StatusMultiStatus, status)
	requireJSON(t, headers)
	assert.Equal(t, `{"events":[`+
		`{"server_uuid":"`+missing+`","name":"network-vif-plugged","status":"failed","code":404},`+
		`{"name":"power-update","server_uuid":"`+fixtureServerID+`","status":"failed","code":400},`+
		`{"status":"completed","name":"network-vif-unplugged","server_uuid":"`+fixtureServerID+`","tag":"port","code":200},`+
		`{"name":"power-update","server_uuid":"`+fixtureServerID+`","tag":"POWER_OFF","status":"completed","code":200}]}`,
		strings.TrimSpace(string(body)))
	requestID := headers.Get("X-Openstack-Request-Id")
	actionStatus, _, action := computeCall(t, instance, admin, http.MethodGet,
		"/servers/"+fixtureServerID+"/os-instance-actions/"+requestID, "")
	require.Equal(t, http.StatusOK, actionStatus, "%s", action)
	var shown struct {
		InstanceAction struct {
			Action    string `json:"action"`
			ProjectID string `json:"project_id"`
		} `json:"instanceAction"`
	}
	require.NoError(t, json.Unmarshal(action, &shown))
	assert.Equal(t, "stop", shown.InstanceAction.Action)
	assert.Equal(t, projectID, shown.InstanceAction.ProjectID)
	serverStatus, _, server := computeCall(t, instance, admin, http.MethodGet, "/servers/"+fixtureServerID, "")
	require.Equal(t, http.StatusOK, serverStatus)
	assert.Contains(t, string(server), `"status":"ACTIVE"`)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_external_events.py#L29-L30
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_external_events.py#L138-L149
func TestNovaServerExternalEventsAcceptAcceleratorBindingFrom282(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")

	status, _, body := externalEventsCall(t, instance, admin, "2.82", `{"events":[`+
		`{"name":"accelerator-request-bound","server_uuid":"`+fixtureServerID+`"},`+
		`{"name":"accelerator-request-bound","server_uuid":"`+fixtureServerID+`","tag":"arq"}]}`)

	assert.Equal(t, http.StatusMultiStatus, status)
	assert.Equal(t, `{"events":[`+
		`{"name":"accelerator-request-bound","server_uuid":"`+fixtureServerID+`","status":"failed","code":400},`+
		`{"name":"accelerator-request-bound","server_uuid":"`+fixtureServerID+`","tag":"arq","status":"completed","code":200}]}`,
		strings.TrimSpace(string(body)))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_external_events.py#L150-L170
func TestNovaServerExternalEventsRefuseUnplacedServers(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	shelveStatus, _, shelved := computeCall(t, instance, admin, http.MethodPost,
		"/servers/"+fixtureServerID+"/action", `{"shelve":null}`)
	require.Equal(t, http.StatusAccepted, shelveStatus, "%s", shelved)

	status, _, body := externalEventsCall(t, instance, admin, "2.51",
		`{"events":[{"name":"volume-extended","server_uuid":"`+fixtureServerID+`","tag":"volume"}]}`)

	assert.Equal(t, http.StatusMultiStatus, status)
	assert.Equal(t, `{"events":[{"name":"volume-extended","server_uuid":"`+fixtureServerID+
		`","tag":"volume","status":"failed","code":422}]}`, strings.TrimSpace(string(body)))
}
