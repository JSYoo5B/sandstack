package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/create_backup.py#L33-L102
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L4745-L4785
func TestComputeBackupRotationWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	imageClient := newSnapshotImageClient(t, provider)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	token := provider.Token()
	action := "/servers/" + serverID + "/action"
	backup := func(version, body string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, version, http.MethodPost, action, body)
	}
	listed := func() map[string]images.Image {
		t.Helper()
		pages, err := images.List(imageClient, images.ListOpts{}).AllPages(t.Context())
		require.NoError(t, err)
		all, err := images.ExtractImages(pages)
		require.NoError(t, err)
		found := map[string]images.Image{}
		for _, image := range all {
			if image.Properties["image_type"] == "backup" {
				found[image.ID] = image
			}
		}
		return found
	}
	created := func(rotation string) string {
		t.Helper()
		status, _, body := backup("2.45",
			`{"createBackup":{"name":"nightly","backup_type":"daily","rotation":`+rotation+`}}`)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		var response map[string]string
		require.NoError(t, json.Unmarshal(body, &response))
		return response["image_id"]
	}

	status, headers, body := backup("2.1", `{"createBackup":{"name":"b","rotation":1}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.Contains(t, string(body), "'backup_type' is a required property")
	status, headers, body = backup("2.1", `{"createBackup":{"name":"b","backup_type":"d","rotation":-1}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)

	first := created("2")
	second := created(`"2"`)
	third := created("2")

	kept := listed()
	assert.Len(t, kept, 2)
	assert.Contains(t, kept, third)
	assert.True(t, kept[first].ID == "" || kept[second].ID == "")
	assert.Equal(t, "daily", kept[third].Properties["backup_type"])

	status, headers, body = backup("2.1", `{"createBackup":{"name":"n","backup_type":"weekly","rotation":0}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, headers.Get("Location"))
	assert.Len(t, listed(), 2)
	status, headers, body = backup("2.1", `{"createBackup":{"name":"n","backup_type":"weekly","rotation":1}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.NotEmpty(t, headers.Get("Location"))
	assert.Len(t, listed(), 3)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/deferred_delete.py#L34-L69
func TestComputeDeferredDeleteActionsWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	server := "/servers/" + fixtureServerID
	act := func(body string) (int, http.Header, []byte) {
		t.Helper()
		return computeCall(t, instance, member, http.MethodPost, server+"/action", body)
	}

	status, headers, body := act(`{"restore":null}`)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Contains(t, string(body),
		"Cannot 'restore' instance "+fixtureServerID+" while it is in vm_state active")

	status, _, body = act(`{"lock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, headers, body = act(`{"restore":null}`)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Contains(t, string(body), "Instance "+fixtureServerID+" is in an invalid state for 'restore'")
	status, headers, body = act(`{"forceDelete":null}`)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Contains(t, string(body), "Instance "+fixtureServerID+" is locked")

	provider := authenticate(t, instance)
	client := newProjectClients(t, provider).compute
	require.NoError(t, servers.Unlock(t.Context(), client, fixtureServerID).ExtractErr())
	require.NoError(t, servers.ForceDelete(t.Context(), client, fixtureServerID).ExtractErr())

	_, err := servers.Get(t.Context(), client, fixtureServerID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
