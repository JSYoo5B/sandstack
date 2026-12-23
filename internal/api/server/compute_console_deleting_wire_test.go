package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5128-L5162
func TestNovaRefusesConsolesWhileDeletingWire(t *testing.T) {
	held := bootServerHoldingForeignFloatingIP(t)
	admin := issueAdminToken(t, held.instance, "").ID
	status, _, body := computeVersionCall(t, held.instance, admin, "2.11", http.MethodPut,
		"/os-services/force-down", `{"host":"sandstack","binary":"nova-compute","forced_down":true}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	require.Error(t, servers.Delete(t.Context(), held.clients.compute, held.serverID).ExtractErr())
	server := "/servers/" + held.serverID

	status, headers, body := computeCall(t, held.instance, held.token, http.MethodPost, server+"/action",
		`{"os-getVNCConsole":{"type":"novnc"}}`)

	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Cannot 'get_vnc_console' instance "+held.serverID+" while it is in task_state deleting",
		status, headers, body)
	for _, check := range []struct {
		version, path, body string
	}{
		{"2.1", "/action", `{"os-getSerialConsole":{"type":"serial"}}`},
		{"2.6", "/remote-consoles", `{"remote_console":{"protocol":"vnc","type":"novnc"}}`},
	} {
		status, _, body := computeVersionCall(t, held.instance, held.token, check.version, http.MethodPost,
			server+check.path, check.body)

		assert.Equal(t, http.StatusInternalServerError, status, "%s", body)
		assert.Contains(t, string(body), "nova.exception.InstanceInvalidState")
	}
}
