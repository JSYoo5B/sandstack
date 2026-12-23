package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servergroups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L141-L185
func TestNeverLaunchedServerStateRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	group, err := servergroups.Create(t.Context(), clients.compute, servergroups.CreateOpts{
		Name: "web", Policies: []string{"anti-affinity"},
	}).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, bootGroupMember(t, clients.compute, "first", group.ID), "ACTIVE")
	serverID := bootGroupMember(t, clients.compute, "second", group.ID)
	waitForServer(t, clients.compute, serverID, "ERROR")
	path := "/servers/" + serverID
	status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodPost, path+"/action",
		`{"os-resetState":{"state":"active"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	for _, test := range []struct {
		method, suffix, body, action string
	}{
		{http.MethodPost, "/action", `{"os-stop":null}`, "stop"},
		{http.MethodPost, "/action", `{"reboot":{"type":"HARD"}}`, "reboot"},
		{http.MethodPost, "/action", `{"pause":null}`, "pause"},
		{http.MethodPost, "/action", `{"suspend":null}`, "suspend"},
		{http.MethodPost, "/metadata", `{"metadata":{"a":"b"}}`, "update metadata"},
		{http.MethodPost, "/os-interface", `{"interfaceAttachment":{}}`, "attach_interface"},
		{http.MethodPost, "/os-volume_attachments", `{"volumeAttachment":{"volumeId":"` + serverID + `"}}`,
			"attach_volume"},
	} {
		status, headers, body := computeVersionCall(t, instance, member, "2.1", test.method, path+test.suffix, test.body)

		requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
			"Instance "+serverID+" is in an invalid state for '"+test.action+"'", status, headers, body)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3811-L3814
func TestRebuildPreservingEphemeralFailsAfterAcceptanceWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	rebuild := func(preserve string) (int, []byte) {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost,
			"/servers/"+fixtureServerID+"/action",
			`{"rebuild":{"imageRef":"`+fixtureImageID+`","preserve_ephemeral":`+preserve+`}}`)
		return status, body
	}

	skippedStatus, skipped := rebuild(`false`)
	status, body := rebuild(`"yes"`)

	require.Equal(t, http.StatusAccepted, skippedStatus, "%s", skipped)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, actions := computeVersionCall(t, instance, member, "2.1", http.MethodGet,
		"/servers/"+fixtureServerID+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status, "%s", actions)
	assert.Contains(t, string(actions), `"message":"Error"`)
}
