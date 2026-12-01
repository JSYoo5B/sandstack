package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/attachinterfaces"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/secgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/attach_interfaces.py#L149-L241
func TestGophercloudMutatesNetworksThroughEncodedServerPaths(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "network-mutations", fixtureImageID)
	encoded := strings.Replace(serverID, "-", "%2D", 1)
	ctx := t.Context()
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for _, suffix := range []string{"/stale-detail", "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut,
			"/_sandstack/compute/servers/"+serverID+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}

	attached, err := attachinterfaces.Create(ctx, clients.compute, encoded,
		attachinterfaces.CreateOpts{NetworkID: fixtureNetworkID}).Extract()
	require.NoError(t, err)
	require.Len(t, listInterfaces(t, clients.compute, serverID), 2)
	boundPorts := serverPorts(t, clients.network, serverID)
	require.Len(t, boundPorts, 2)
	assert.Equal(t, serverID, boundPorts[1].DeviceID)
	group, err := groups.Create(ctx, clients.network, groups.CreateOpts{Name: "literal%2Dgroup"}).Extract()
	require.NoError(t, err)

	// The group name comes from JSON and must retain its literal percent text.
	require.NoError(t, secgroups.AddServer(ctx, clients.compute, encoded, group.Name).ExtractErr())
	for _, port := range serverPorts(t, clients.network, serverID) {
		assert.Contains(t, port.SecurityGroups, group.ID)
	}
	require.NoError(t, secgroups.RemoveServer(ctx, clients.compute, encoded, group.Name).ExtractErr())
	for _, port := range serverPorts(t, clients.network, serverID) {
		assert.NotContains(t, port.SecurityGroups, group.ID)
	}
	require.NoError(t, attachinterfaces.Delete(ctx, clients.compute, encoded, attached.PortID).ExtractErr())
	_, err = ports.Get(ctx, clients.network, attached.PortID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Len(t, listInterfaces(t, clients.compute, serverID), 1)

	_, err = servers.Get(ctx, clients.compute, serverID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	_, err = servers.Get(ctx, clients.compute, serverID).Extract()
	assert.NoError(t, err)
}

func TestEncodedInterfaceChildDeletionChangesTheActualBinding(t *testing.T) {
	for _, preserve := range []bool{false, true} {
		t.Run(fmt.Sprintf("preserve port %t", preserve), func(t *testing.T) {
			instance := startServer(t, "")
			clients := newBootClients(t, instance)
			prepareBootNetwork(t, clients.network)
			serverID := bootImageServer(t, clients.compute, "detach-child", fixtureImageID)
			ctx := t.Context()
			opts := attachinterfaces.CreateOpts{NetworkID: fixtureNetworkID}
			if preserve {
				port, err := ports.Create(ctx, clients.network, ports.CreateOpts{NetworkID: fixtureNetworkID}).Extract()
				require.NoError(t, err)
				opts = attachinterfaces.CreateOpts{PortID: port.ID}
			}
			attached, err := attachinterfaces.Create(ctx, clients.compute, serverID, opts).Extract()
			require.NoError(t, err)
			encodedChild := strings.Replace(attached.PortID, "-", "%2D", 1)
			require.Len(t, listInterfaces(t, clients.compute, serverID), 2)

			require.NoError(t, attachinterfaces.Delete(ctx, clients.compute, serverID, encodedChild).ExtractErr())

			assert.Len(t, listInterfaces(t, clients.compute, serverID), 1,
				"a successful delete must remove the encoded known interface")
			port, err := ports.Get(ctx, clients.network, attached.PortID).Extract()
			if preserve {
				require.NoError(t, err)
				assert.Empty(t, port.DeviceID)
				assert.Empty(t, port.DeviceOwner)
			} else {
				assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
			}
		})
	}
}

func TestEncodedNetworkMutationsPreserveGuardsAndBodyValues(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "mutation-guards", fixtureImageID)
	encoded := strings.Replace(serverID, "-", "%2D", 1)
	ctx := t.Context()
	interfaces := listInterfaces(t, clients.compute, serverID)
	require.Len(t, interfaces, 1)
	portID := interfaces[0].PortID
	encodedChild := strings.Replace(portID, "-", "%2D", 1)
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prefix := computePath + "/servers/"
	body := fmt.Sprintf(`{"interfaceAttachment":{"net_id":%q}}`, fixtureNetworkID)
	second := authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, denied := range []struct {
		token  string
		status int
	}{
		{"", http.StatusUnauthorized}, {"invalid", http.StatusUnauthorized},
		{second.Token(), http.StatusNotFound}, {unscoped.Token(), http.StatusForbidden},
	} {
		status, _, response := request(t, instance, http.MethodPost, prefix+encoded+"/os-interface", body,
			map[string]string{"X-Auth-Token": denied.token})
		assert.Equal(t, denied.status, status, "%s", response)
	}
	status, _, response := request(t, instance, http.MethodPost,
		prefix+strings.Replace(serverID, "-", "%252D", 1)+"/os-interface", body, auth)
	assert.Equal(t, http.StatusNotFound, status, "%s", response)
	for _, field := range []string{"net_id", "port_id"} {
		id := fixtureNetworkID
		if field == "port_id" {
			id = portID
		}
		payload := fmt.Sprintf(`{"interfaceAttachment":{%q:%q}}`, field, strings.Replace(id, "-", "%2D", 1))
		status, _, response := request(t, instance, http.MethodPost, prefix+encoded+"/os-interface", payload, auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s", response)
	}

	// Unknown port deletion remains idempotent; a double-encoded known ID is unknown.
	for _, child := range []string{"missing%2Dport", strings.Replace(portID, "-", "%252D", 1)} {
		require.NoError(t, attachinterfaces.Delete(ctx, clients.compute, encoded, child).ExtractErr())
	}
	remaining := listInterfaces(t, clients.compute, serverID)
	require.Len(t, remaining, 1)
	assert.Equal(t, portID, remaining[0].PortID)

	require.NoError(t, servers.Lock(ctx, clients.compute, serverID).ExtractErr())
	_, err := attachinterfaces.Create(ctx, clients.compute, encoded,
		attachinterfaces.CreateOpts{NetworkID: fixtureNetworkID}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	err = attachinterfaces.Delete(ctx, clients.compute, encoded, encodedChild).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	// Security group actions retain their existing behavior on a locked server.
	group, err := groups.Create(ctx, clients.network, groups.CreateOpts{Name: "locked%2Dgroup"}).Extract()
	require.NoError(t, err)
	require.NoError(t, secgroups.AddServer(ctx, clients.compute, encoded, group.Name).ExtractErr())
	require.NoError(t, secgroups.RemoveServer(ctx, clients.compute, encoded, group.ID).ExtractErr())
	require.NoError(t, servers.Unlock(ctx, clients.compute, serverID).ExtractErr())
	require.NoError(t, servers.Suspend(ctx, clients.compute, serverID).ExtractErr())
	_, err = attachinterfaces.Create(ctx, clients.compute, encoded,
		attachinterfaces.CreateOpts{NetworkID: fixtureNetworkID}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	err = attachinterfaces.Delete(ctx, clients.compute, encoded, encodedChild).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
}
