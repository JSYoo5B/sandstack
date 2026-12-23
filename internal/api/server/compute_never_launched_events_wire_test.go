package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_external_events.py#L98-L179
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6147-L6169
func TestNovaHeldServerRefusesEventsAndAssistedSnapshots(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/compute/hold-builds", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")

	for _, name := range []string{
		"network-changed", "network-vif-plugged", "network-vif-unplugged", "network-vif-deleted",
		"volume-extended", "power-update", "accelerator-request-bound", "volume-reimaged",
	} {
		for _, tag := range []string{`,"tag":"t"`, ""} {
			want := 422
			if tag == "" && (name == "volume-extended" || name == "power-update" ||
				name == "accelerator-request-bound") {
				want = 400
			}
			event := fmt.Sprintf(`{"name":%q,"server_uuid":%q%s`, name, created.ID, tag)

			status, _, body = externalEventsCall(t, instance, admin, "2.93", `{"events":[`+event+`}]}`)

			assert.Equal(t, http.StatusMultiStatus, status, name)
			assert.Equal(t, fmt.Sprintf(`{"events":[%s,"status":"failed","code":%d}]}`, event, want),
				strings.TrimSpace(string(body)))
		}
	}

	status, _, body = computeCall(t, instance, admin, http.MethodPost, "/os-assisted-volume-snapshots",
		`{"snapshot":{"volume_id":"`+rootID+`","create_info":{"snapshot_id":"s","type":"qcow2","new_file":"f"}}}`)

	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Instance `+created.ID+` is not ready"}}`, string(body))
	status, _, body = computeCall(t, instance, admin, http.MethodDelete,
		"/os-assisted-volume-snapshots/s?delete_info=%7B%22volume_id%22%3A%22"+rootID+"%22%7D", "")
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, string(body), "Instance "+created.ID+" is not ready")
}
