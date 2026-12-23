package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servergroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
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

	for _, action := range []string{`{"os-stop":null}`, `{"os-start":null}`} {
		status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, path+"/action", action)

		requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
			"Instance "+serverID+" is not ready", status, headers, body)
	}
	status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, path+"/action",
		`{"os-getConsoleOutput":{}}`)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Instance "+serverID+" is not ready", status, headers, body)
	_, err = servers.ShowConsoleOutput(t.Context(), clients.compute, serverID, servers.ShowConsoleOutputOpts{}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	for action, method := range map[string]string{`{"unpause":null}`: "unpause", `{"resume":null}`: "resume"} {
		status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, path+"/action", action)

		requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
			"Cannot '"+method+"' instance "+serverID+" while it is in vm_state active", status, headers, body)
	}

	for _, test := range []struct {
		method, suffix, body, action string
	}{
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

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5452-L5457
func TestNeverLaunchedServerDetachAndMetadataDeleteWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	volumeID := createBootableVolume(t, instance, clients.volume)
	group, err := servergroups.Create(t.Context(), clients.compute, servergroups.CreateOpts{
		Name: "web", Policies: []string{"anti-affinity"},
	}).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, bootGroupMember(t, clients.compute, "first", group.ID), "ACTIVE")
	status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, "/servers",
		`{"server":{"name":"second","flavorRef":"1","imageRef":"`+fixtureImageID+`",`+
			`"metadata":{"a":"b"},"block_device_mapping_v2":[`+
			`{"source_type":"image","destination_type":"local","uuid":"`+fixtureImageID+`","boot_index":0},`+
			`{"source_type":"volume","destination_type":"volume","uuid":"`+volumeID+`"}]},`+
			`"os:scheduler_hints":{"group":"`+group.ID+`"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	serverID := created.Server.ID
	waitForServer(t, clients.compute, serverID, "ERROR")
	path := "/servers/" + serverID

	for _, state := range []string{"error", "active"} {
		status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodPost, path+"/action",
			`{"os-resetState":{"state":"`+state+`"}}`)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		for suffix, action := range map[string]string{
			"/os-volume_attachments/" + volumeID: "detach_volume", "/metadata/a": "delete metadata",
		} {
			message := "Instance " + serverID + " is in an invalid state for '" + action + "'"
			if state == "error" {
				message = "Cannot '" + action + "' instance " + serverID + " while it is in vm_state error"
			}

			status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodDelete, path+suffix, "")

			requireNovaMessage(t, http.StatusConflict, "conflictingRequest", message, status, headers, body)
		}
	}
}
