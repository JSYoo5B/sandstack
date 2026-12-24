package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type heldPortServer struct {
	instance     *httptest.Server
	clients      bootClients
	adminNetwork *gophercloud.ServiceClient
	token        string
	serverID     string
	portID       string
	floatingIPID string
}

func bootServerHoldingForeignFloatingIP(t *testing.T) heldPortServer {
	t.Helper()
	instance := startServer(t, "")
	member := authenticate(t, instance)
	resources := createFloatingIPResources(t, member)
	admin := issueAdminToken(t, instance, "")
	clients := newBootClients(t, instance)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{UUID: resources.networkID}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	owned := serverPorts(t, clients.network, created.ID)
	require.Len(t, owned, 1)
	adminNetwork := adminNetworkClient(t, instance.URL, admin.ID)
	attached, err := floatingips.Create(t.Context(), adminNetwork, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: owned[0].ID, ProjectID: admin.Project.ID,
	}).Extract()
	require.NoError(t, err)
	return heldPortServer{
		instance: instance, clients: clients, adminNetwork: adminNetwork, token: member.Token(),
		serverID: created.ID, portID: owned[0].ID, floatingIPID: attached.ID,
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L1818-L1858
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3138-L3167
func TestNovaDeleteKeepsServerWhosePortCannotBeDeleted(t *testing.T) {
	held := bootServerHoldingForeignFloatingIP(t)
	ctx := t.Context()

	deleted := servers.Delete(ctx, held.clients.compute, held.serverID)

	require.NoError(t, deleted.ExtractErr())
	server, err := servers.Get(ctx, held.clients.compute, held.serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ERROR", server.Status)
	assert.Equal(t, http.StatusInternalServerError, server.Fault.Code)
	assert.Equal(t, "Conflict", server.Fault.Message)
	port, err := ports.Get(ctx, held.clients.network, held.portID).Extract()
	require.NoError(t, err)
	assert.Equal(t, held.serverID, port.DeviceID)
	action, events := actionEvents(t, held.instance, held.token, "2.51", held.serverID,
		deleted.Header.Get("X-Openstack-Request-Id"))
	assert.Equal(t, "delete", action["action"])
	assert.Equal(t, "Error", action["message"])
	require.Len(t, events, 1)
	assert.Equal(t, "compute_terminate_instance", events[0]["event"])
	assert.Equal(t, "Error", events[0]["result"])
	_, events = actionEvents(t, held.instance, issueAdminToken(t, held.instance, "").ID, "2.84", held.serverID,
		deleted.Header.Get("X-Openstack-Request-Id"))
	require.Len(t, events, 1)
	assert.Equal(t, "Conflict", events[0]["details"])

	require.NoError(t, floatingips.Delete(ctx, held.adminNetwork, held.floatingIPID).ExtractErr())
	require.NoError(t, servers.Delete(ctx, held.clients.compute, held.serverID).ExtractErr())
	_, err = servers.Get(ctx, held.clients.compute, held.serverID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = ports.Get(ctx, held.clients.network, held.portID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2738-L2764
func TestNovaLocalDeleteFailsWhenPortCannotBeDeletedWire(t *testing.T) {
	for _, test := range []struct{ name, body string }{
		{"delete", ""},
		{"force delete", `{"forceDelete":null}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			held := bootServerHoldingForeignFloatingIP(t)
			ctx := t.Context()
			require.NoError(t, servers.Shelve(ctx, held.clients.compute, held.serverID).ExtractErr())
			waitForServer(t, held.clients.compute, held.serverID, "SHELVED_OFFLOADED")
			method, path := http.MethodDelete, computePath+"/servers/"+held.serverID
			if test.body != "" {
				method, path = http.MethodPost, path+"/action"
			}

			status, _, body := request(t, held.instance, method, path, test.body,
				map[string]string{"X-Auth-Token": held.token})

			assert.Equal(t, http.StatusInternalServerError, status)
			assert.JSONEq(t, `{"computeFault":{"code":500,"message":"Unexpected API Error. Please report this at `+
				`http://bugs.launchpad.net/nova/ and attach the Nova API log if possible.\n`+
				`<class 'neutronclient.common.exceptions.Conflict'>"}}`, string(body))
			server, err := servers.Get(ctx, held.clients.compute, held.serverID).Extract()
			require.NoError(t, err)
			assert.Equal(t, "SHELVED_OFFLOADED", server.Status)
			assert.Equal(t, "deleting", server.TaskState)
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2602-L2622
func TestNovaDeleteIgnoresServerLeftDeletingOnRunningHostWire(t *testing.T) {
	held := bootServerHoldingForeignFloatingIP(t)
	ctx := t.Context()
	admin := issueAdminToken(t, held.instance, "").ID
	forceDown := func(down string) {
		t.Helper()
		status, _, body := computeVersionCall(t, held.instance, admin, "2.11", http.MethodPut,
			"/os-services/force-down", `{"host":"sandstack","binary":"nova-compute","forced_down":`+down+`}`)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	forceDown("true")
	err := servers.Delete(ctx, held.clients.compute, held.serverID).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusInternalServerError), "%v", err)
	require.NoError(t, floatingips.Delete(ctx, held.adminNetwork, held.floatingIPID).ExtractErr())
	forceDown("false")

	require.NoError(t, servers.Delete(ctx, held.clients.compute, held.serverID).ExtractErr())

	server, err := servers.Get(ctx, held.clients.compute, held.serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "deleting", server.TaskState)
	status, _, body := computeVersionCall(t, held.instance, held.token, "2.1", http.MethodGet,
		"/servers/"+held.serverID+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotContains(t, string(body), `"action":"delete"`)

	forceDown("true")
	require.NoError(t, servers.Delete(ctx, held.clients.compute, held.serverID).ExtractErr())
	_, err = servers.Get(ctx, held.clients.compute, held.serverID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
