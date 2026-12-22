package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/diagnostics"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_password.py#L33-L62
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_password.py#L34-L63
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_diagnostics.py#L40-L63
func TestComputeGuestRequestsWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	reader := computeRoleToken(t, instance, projectID, "reader")
	admin := issueAdminToken(t, instance, "").ID
	server := "/servers/" + fixtureServerID
	change := `{"changePassword":{"adminPass":"fixture"}}`

	status, headers, body := computeCall(t, instance, reader, http.MethodGet, server+"/os-server-password", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"password":""}`, string(body))
	status, headers, body = computeCall(t, instance, reader, http.MethodDelete, server+"/os-server-password", "")
	requireNovaPolicyRefusal(t, "os_compute_api:os-server-password:clear", status, headers, body)
	status, _, body = computeCall(t, instance, member, http.MethodDelete, server+"/os-server-password", "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	status, headers, body = computeCall(t, instance, member, http.MethodGet, server+"/diagnostics", "")
	requireNovaPolicyRefusal(t, "os_compute_api:os-server-diagnostics", status, headers, body)
	status, _, body = computeCall(t, instance, admin, http.MethodGet, server+"/diagnostics", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"cpu0_time":17300000000`)
	status, _, body = computeVersionCall(t, instance, admin, "2.48", http.MethodGet, server+"/diagnostics", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"driver":"libvirt"`)

	status, headers, body = computeCall(t, instance, member, http.MethodPost, server+"/action",
		`{"changePassword":{}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.Contains(t, string(body),
		"Invalid input for field/attribute changePassword. Value: {}. 'adminPass' is a required property")
	status, _, body = computeCall(t, instance, member, http.MethodPost, server+"/action", change)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	status, _, body = computeCall(t, instance, member, http.MethodGet, server+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"action":"changePassword"`)

	status, _, body = computeCall(t, instance, admin, http.MethodPost, server+"/action", `{"os-stop":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, headers, body = computeCall(t, instance, member, http.MethodPost, server+"/action", change)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Contains(t, string(body),
		"Cannot 'changePassword' instance "+fixtureServerID+" while it is in vm_state stopped")
	status, headers, body = computeCall(t, instance, admin, http.MethodGet, server+"/diagnostics", "")
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Contains(t, string(body),
		"Cannot 'get_diagnostics' instance "+fixtureServerID+" while it is in power state shutdown")

	status, _, body = computeCall(t, instance, member, http.MethodPost, server+"/action", `{"lock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, headers, body = computeCall(t, instance, member, http.MethodPost, server+"/action", change)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Contains(t, string(body),
		"Instance "+fixtureServerID+" is in an invalid state for 'changePassword'")

	status, headers, body = computeCall(t, instance, member, http.MethodGet,
		"/servers/00000000-0000-4000-8000-000000000000/os-server-password", "")
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
}

func TestGophercloudRunsComputeGuestRequests(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := newProjectClients(t, provider).compute
	admin := *provider
	admin.ReauthFunc = nil
	admin.SetToken(issueAdminToken(t, instance, "").ID)
	adminClient := *client
	adminClient.ProviderClient = &admin
	adminClient.Endpoint = instance.URL + computePath + "/"
	adminClient.ResourceBase = ""
	ctx := t.Context()

	require.NoError(t, servers.ChangeAdminPassword(ctx, client, fixtureServerID, "fixture").ExtractErr())
	password, err := servers.GetPassword(ctx, client, fixtureServerID).ExtractPassword(nil)
	require.NoError(t, err)
	assert.Empty(t, password)
	usage, err := diagnostics.Get(ctx, &adminClient, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Contains(t, usage, "cpu0_time")
}
