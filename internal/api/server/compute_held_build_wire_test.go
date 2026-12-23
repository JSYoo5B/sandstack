package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2881-L2895
func TestNovaHeldBuildHasNoHostWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/compute/hold-builds", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1", ImageRef: fixtureImageID,
	}, nil).Extract()
	require.NoError(t, err)
	path := "/servers/" + created.ID

	for _, action := range []string{`{"os-stop":null}`, `{"os-start":null}`, `{"os-getConsoleOutput":{}}`} {
		status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, path+"/action", action)

		requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
			"Instance "+created.ID+" is not ready", status, headers, body)
	}
	status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, path+"/action",
		`{"reboot":{"type":"HARD"}}`)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Cannot 'reboot' instance "+created.ID+" while it is in vm_state building", status, headers, body)

	require.NoError(t, servers.Delete(t.Context(), clients.compute, created.ID).ExtractErr())
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+created.ID+"/complete-create", "", admin)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}
