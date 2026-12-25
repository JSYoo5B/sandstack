package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1403-L1468
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py
func TestNovaImageOfServerWithDeletedVolumeWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	rootID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	for _, action := range []string{
		`{"os-reset_status":{"status":"available","attach_status":"detached"}}`,
		`{"os-force_delete":{}}`,
	} {
		status, _, body := request(t, instance, http.MethodPost,
			volumePath+"/"+projectID+"/volumes/"+rootID+"/action", action,
			map[string]string{"X-Auth-Token": admin})
		require.Equal(t, http.StatusAccepted, status, "%s", body)
	}

	status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost,
		"/servers/"+created.ID+"/action", `{"createImage":{"name":"copy"}}`)

	requireNovaMessage(t, http.StatusInternalServerError, "computeFault",
		"Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ "+
			"and attach the Nova API log if possible.\n<class 'nova.exception.VolumeNotFound'>",
		status, headers, body)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota.py
func TestNovaImageOfVolumeWithHiddenTypeWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	headers := map[string]string{"X-Auth-Token": admin}
	call := func(method, path, body string) []byte {
		t.Helper()
		status, _, response := request(t, instance, method, volumePath+"/"+projectID+path, body, headers)
		require.Less(t, status, http.StatusMultipleChoices, "%s", response)
		return response
	}
	var created struct {
		Type struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	require.NoError(t, json.Unmarshal(call(http.MethodPost, "/types",
		`{"volume_type":{"name":"private","os-volume-type-access:is_public":false}}`), &created))
	typeAction := "/types/" + created.Type.ID + "/action"
	call(http.MethodPost, typeAction, `{"addProjectAccess":{"project":"`+projectID+`"}}`)
	root, err := volumes.Create(t.Context(), clients.volume, volumes.CreateOpts{
		Size: 1, ImageID: fixtureImageID, VolumeType: "private",
	}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+root.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	server, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: root.ID,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	call(http.MethodPost, typeAction, `{"removeProjectAccess":{"project":"`+projectID+`"}}`)

	status, responseHeaders, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost,
		"/servers/"+server.ID+"/action", `{"createImage":{"name":"copy"}}`)

	requireNovaMessage(t, http.StatusInternalServerError, "computeFault",
		"Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ "+
			"and attach the Nova API log if possible.\n<class 'nova.exception.VolumeNotFound'>",
		status, responseHeaders, body)
}
