package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2606-L2692
func TestNovaDeleteRecordsConfirmResizeAndLocalDeleteWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	ctx := t.Context()
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	boot := func() string {
		created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
			Name: "web", ImageRef: fixtureImageID, FlavorRef: "1",
		}, nil).Extract()
		require.NoError(t, err)
		return created.ID
	}
	type recorded struct {
		Action string
		Events []string
	}
	actions := func(serverID string) []recorded {
		path := "/servers/" + serverID + "/os-instance-actions"
		status, _, body := computeVersionCall(t, instance, admin, "2.21", http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var list struct {
			InstanceActions []struct {
				Action    string `json:"action"`
				RequestID string `json:"request_id"`
			} `json:"instanceActions"`
		}
		require.NoError(t, json.Unmarshal(body, &list))
		var found []recorded
		for _, item := range list.InstanceActions {
			status, _, body := computeVersionCall(t, instance, admin, "2.21", http.MethodGet,
				path+"/"+item.RequestID, "")
			require.Equal(t, http.StatusOK, status, "%s", body)
			var shown struct {
				InstanceAction struct {
					Events []struct {
						Event string `json:"event"`
					} `json:"events"`
				} `json:"instanceAction"`
			}
			require.NoError(t, json.Unmarshal(body, &shown))
			entry := recorded{Action: item.Action}
			for _, event := range shown.InstanceAction.Events {
				entry.Events = append(entry.Events, event.Event)
			}
			found = append(found, entry)
		}
		return found
	}
	resized, stranded := boot(), boot()
	require.NoError(t, servers.Resize(ctx, clients.compute, resized, servers.ResizeOpts{FlavorRef: "2"}).ExtractErr())

	require.NoError(t, servers.Delete(ctx, clients.compute, resized).ExtractErr())
	status, _, body := computeVersionCall(t, instance, admin, "2.11", http.MethodPut, "/os-services/force-down",
		`{"host":"sandstack","binary":"nova-compute","forced_down":true}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	require.NoError(t, servers.Delete(ctx, clients.compute, stranded).ExtractErr())

	terminate := []string{"compute_terminate_instance"}
	deleted := actions(resized)
	require.Len(t, deleted, 4)
	assert.Equal(t, []recorded{
		{Action: "delete", Events: terminate}, {Action: "confirmResize", Events: terminate},
	}, deleted[:2])
	assert.Equal(t, recorded{Action: "delete"}, actions(stranded)[0])
}
