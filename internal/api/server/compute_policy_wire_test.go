package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const computePolicyPassword = "compute-policy-password"

func computeRoleToken(t *testing.T, instance *httptest.Server, projectID, roleName string) string {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/users",
		fmt.Sprintf(`{"user":{"name":%q,"domain_id":"default","password":%q}}`,
			"compute-"+roleName, computePolicyPassword))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var user struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	require.NoError(t, json.Unmarshal(data, &user))
	status, data = keystoneRequest(t, instance, admin, http.MethodGet, "/roles?name="+roleName, "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var listed struct {
		Roles []struct {
			ID string `json:"id"`
		} `json:"roles"`
	}
	require.NoError(t, json.Unmarshal(data, &listed))
	require.Len(t, listed.Roles, 1)
	status, data = keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+projectID+"/users/"+user.User.ID+"/roles/"+listed.Roles[0].ID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)

	status, headers, body := request(t, instance, http.MethodPost, tokensPath, fmt.Sprintf(`{"auth":{
  "identity":{"methods":["password"],"password":{"user":{"id":%q,"password":%q}}},
  "scope":{"project":{"id":%q}}
}}`, user.User.ID, computePolicyPassword, projectID), nil)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var issued struct {
		Token struct {
			Roles []struct {
				Name string `json:"name"`
			} `json:"roles"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &issued))
	names := make([]string, len(issued.Token.Roles))
	for i, role := range issued.Token.Roles {
		names[i] = role.Name
	}
	require.Contains(t, names, roleName)
	if roleName == "reader" {
		require.NotContains(t, names, "member")
	}
	return headers.Get("X-Subject-Token")
}

func primaryComputeToken(t *testing.T, instance *httptest.Server) (string, string) {
	t.Helper()
	status, headers, body := request(t, instance, http.MethodPost, tokensPath, scopedPasswordRequest, nil)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var issued struct {
		Token struct {
			Project namedResource `json:"project"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &issued))
	return headers.Get("X-Subject-Token"), issued.Token.Project.ID
}

func computeCall(
	t *testing.T, instance *httptest.Server, token, method, path, body string,
) (int, http.Header, []byte) {
	t.Helper()
	return request(t, instance, method, computePath+path, body, map[string]string{"X-Auth-Token": token})
}

func requireNovaPolicyRefusal(t *testing.T, rule string, status int, headers http.Header, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusForbidden, status, "%s", body)
	assert.Equal(t, "application/json; charset=UTF-8", headers.Get("Content-Type"))
	assert.JSONEq(t, `{"forbidden":{"code":403,"message":"Policy doesn't allow `+rule+` to be performed."}}`,
		string(body))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/base.py#L84-L144
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/exception.py#L204-L205
func TestComputeReaderOnlyTokenIsRefusedOnWrites(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	reader := computeRoleToken(t, instance, projectID, "reader")
	server := "/servers/" + fixtureServerID
	_, _, before := computeCall(t, instance, member, http.MethodGet, server, "")

	refused := []struct {
		rule, method, path, body string
	}{
		{"os_compute_api:servers:update", http.MethodPut, server, `{"server":{"name":"renamed"}}`},
		{"os_compute_api:servers:delete", http.MethodDelete, server, ""},
		{"os_compute_api:servers:stop", http.MethodPost, server + "/action", `{"os-stop":null}`},
		{"os_compute_api:os-lock-server:lock", http.MethodPost, server + "/action", `{"lock":null}`},
		{"os_compute_api:servers:create_image", http.MethodPost, server + "/action", `{"createImage":{"name":"i"}}`},
		{"os_compute_api:server-metadata:create", http.MethodPost, server + "/metadata", `{"metadata":{"k":"v"}}`},
		{"os_compute_api:server-metadata:delete", http.MethodDelete, server + "/metadata/missing", ""},
		{"os_compute_api:servers:create", http.MethodPost, "/servers",
			`{"server":{"name":"new","imageRef":"962a0750-d2e0-4400-88e0-a9ad35758eac","flavorRef":"1"}}`},
		{"os_compute_api:os-server-groups:create", http.MethodPost, "/os-server-groups",
			`{"server_group":{"name":"g","policies":["affinity"]}}`},
	}
	for _, call := range refused {
		t.Run(call.rule, func(t *testing.T) {
			status, headers, body := computeCall(t, instance, reader, call.method, call.path, call.body)

			requireNovaPolicyRefusal(t, call.rule, status, headers, body)
		})
	}

	showStatus, _, after := computeCall(t, instance, reader, http.MethodGet, server, "")
	listStatus, _, _ := computeCall(t, instance, reader, http.MethodGet, "/servers/detail", "")
	metadataStatus, _, _ := computeCall(t, instance, reader, http.MethodGet, server+"/metadata", "")
	keyPairStatus, _, keyPair := computeCall(t, instance, reader, http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"reader-key"}}`)

	assert.Equal(t, http.StatusOK, showStatus)
	assert.JSONEq(t, string(before), string(after))
	assert.Equal(t, http.StatusOK, listStatus)
	assert.Equal(t, http.StatusOK, metadataStatus)
	assert.Equal(t, http.StatusOK, keyPairStatus, "%s", keyPair)
}

func TestComputeReaderOnlyRefusalFollowsInstanceLookup(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	reader := computeRoleToken(t, instance, projectID, "reader")

	status, headers, body := computeCall(t, instance, reader, http.MethodPost,
		"/servers/00000000-0000-4000-8000-000000000000/action", `{"os-stop":null}`)
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)

	status, headers, body = computeCall(t, instance, reader, http.MethodPost,
		"/servers/"+fixtureServerID+"/action", `{"reboot":{"type":"WARM"}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L497-L508
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/context.py#L342-L350
func TestComputeAdminReachesAnotherProjectServer(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	other := authenticateSecond(t, instance).Token()
	server := "/servers/" + fixtureServerID

	showStatus, _, shown := computeCall(t, instance, admin, http.MethodGet, server, "")
	putStatus, _, _ := computeCall(t, instance, admin, http.MethodPut, server+"/metadata/owner", `{"meta":{"owner":"admin"}}`)
	otherStatus, otherHeaders, otherBody := computeCall(t, instance, other, http.MethodGet, server, "")
	_, _, metadata := computeCall(t, instance, member, http.MethodGet, server+"/metadata", "")

	require.Equal(t, http.StatusOK, showStatus, "%s", shown)
	assert.Equal(t, projectID, decodeWireComputeServer(t, shown).ProjectID)
	assert.Equal(t, http.StatusOK, putStatus)
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", otherStatus, otherHeaders, otherBody)
	assert.JSONEq(t, `{"metadata":{"owner":"admin"}}`, string(metadata))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/lock_server.py#L57-L67
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5170-L5202
func TestComputeAdminLockNeedsUnlockOverride(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "")
	action := "/servers/" + fixtureServerID + "/action"

	require.Equal(t, http.StatusAccepted, responseStatus(computeCall(t, instance, admin.ID, http.MethodPost, action,
		`{"lock":null}`)))
	status, headers, body := computeCall(t, instance, member, http.MethodPost, action, `{"unlock":null}`)
	requireNovaPolicyRefusal(t, "os_compute_api:os-lock-server:unlock:unlock_override", status, headers, body)
	unlockStatus, _, _ := computeCall(t, instance, admin.ID, http.MethodPost, action, `{"unlock":null}`)
	_, _, actions := computeCall(t, instance, member, http.MethodGet,
		"/servers/"+fixtureServerID+"/os-instance-actions", "")

	assert.Equal(t, http.StatusAccepted, unlockStatus)
	var listed struct {
		Actions []struct {
			Action    string `json:"action"`
			ProjectID string `json:"project_id"`
			UserID    string `json:"user_id"`
		} `json:"instanceActions"`
	}
	require.NoError(t, json.Unmarshal(actions, &listed))
	require.NotEmpty(t, listed.Actions)
	assert.Equal(t, "unlock", listed.Actions[0].Action)
	require.NotNil(t, admin.Project)
	assert.Equal(t, admin.Project.ID, listed.Actions[0].ProjectID)
	assert.Equal(t, admin.User.ID, listed.Actions[0].UserID)
	require.Equal(t, http.StatusAccepted, responseStatus(computeCall(t, instance, member, http.MethodPost, action,
		`{"lock":null}`)))
	assert.Equal(t, http.StatusAccepted, responseStatus(computeCall(t, instance, member, http.MethodPost, action,
		`{"unlock":null}`)))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L64-L76
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/shelve.py#L73-L78
func TestComputeAdminOnlyRules(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	limits := "/limits?tenant_id=" + projectID
	action := "/servers/" + fixtureServerID + "/action"

	status, headers, body := computeCall(t, instance, member, http.MethodGet, limits, "")
	requireNovaPolicyRefusal(t, "os_compute_api:limits:other_project", status, headers, body)
	adminStatus, _, adminLimits := computeCall(t, instance, admin, http.MethodGet, limits, "")
	_, _, ownLimits := computeCall(t, instance, member, http.MethodGet, "/limits", "")
	require.Equal(t, http.StatusOK, adminStatus, "%s", adminLimits)
	assert.JSONEq(t, string(ownLimits), string(adminLimits))

	status, headers, body = computeCall(t, instance, member, http.MethodPost, action, `{"shelveOffload":null}`)
	requireNovaPolicyRefusal(t, "os_compute_api:os-shelve:shelve_offload", status, headers, body)
	status, headers, body = computeCall(t, instance, admin, http.MethodPost, action, `{"shelveOffload":null}`)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Contains(t, string(body), "Cannot 'shelveOffload' instance "+fixtureServerID+" while it is in vm_state ")
}
