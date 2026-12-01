package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/attachinterfaces"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/ips.py#L37-L64
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/attach_interfaces.py#L72-L143
func TestGophercloudReadsEncodedLiveNetworkPathsDuringDetailFaults(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "network-paths", fixtureImageID)
	ctx := t.Context()
	encodedServer := strings.Replace(serverID, "-", "%2D", 1)
	initialInterfaces := listInterfaces(t, clients.compute, serverID)
	require.Len(t, initialInterfaces, 1)
	firstPort := initialInterfaces[0].PortID
	encodedPort := strings.Replace(firstPort, "-", "%2D", 1)
	label := "live %2B + network"
	_, err := networks.Update(ctx, clients.network, fixtureNetworkID, networks.UpdateOpts{Name: &label}).Extract()
	require.NoError(t, err)

	readAddresses := func(id string) map[string][]servers.Address {
		t.Helper()
		pages, err := servers.ListAddresses(clients.compute, id).AllPages(ctx)
		require.NoError(t, err)
		found, err := servers.ExtractAddresses(pages)
		require.NoError(t, err)
		return found
	}
	baseline := readAddresses(serverID)
	require.Len(t, baseline[label], 1)
	assert.Equal(t, baseline, readAddresses(encodedServer))
	assert.Equal(t, initialInterfaces, listInterfaces(t, clients.compute, encodedServer))
	assert.Equal(t, listServerSecurityGroups(t, clients.compute, serverID),
		listServerSecurityGroups(t, clients.compute, encodedServer))
	for _, ids := range [][2]string{{serverID, encodedPort}, {encodedServer, firstPort}, {encodedServer, encodedPort}} {
		shown, err := attachinterfaces.Get(ctx, clients.compute, ids[0], ids[1]).Extract()
		require.NoError(t, err)
		assert.Equal(t, initialInterfaces[0], *shown)
	}

	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := "/_sandstack/compute/servers/" + serverID
	for _, suffix := range []string{"/stale-detail", "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	custom, err := groups.Create(ctx, clients.network, groups.CreateOpts{Name: "live-path-group"}).Extract()
	require.NoError(t, err)
	selected := []string{custom.ID}
	port, err := ports.Create(ctx, clients.network, ports.CreateOpts{
		NetworkID: fixtureNetworkID, SecurityGroups: &selected,
	}).Extract()
	require.NoError(t, err)
	attached, err := attachinterfaces.Create(ctx, clients.compute, serverID,
		attachinterfaces.CreateOpts{PortID: port.ID}).Extract()
	require.NoError(t, err)

	currentAddresses := readAddresses(encodedServer)
	require.Len(t, currentAddresses[label], 2)
	assert.Contains(t, currentAddresses[label], servers.Address{Version: 4, Address: port.FixedIPs[0].IPAddress})
	pages, err := servers.ListAddressesByNetwork(clients.compute, encodedServer, url.PathEscape(label)).AllPages(ctx)
	require.NoError(t, err)
	byNetwork, err := servers.ExtractNetworkAddresses(pages)
	require.NoError(t, err)
	assert.Equal(t, currentAddresses[label], byNetwork)
	assert.Len(t, listInterfaces(t, clients.compute, encodedServer), 2)
	shown, err := attachinterfaces.Get(ctx, clients.compute, encodedServer,
		strings.Replace(port.ID, "-", "%2D", 1)).Extract()
	require.NoError(t, err)
	assert.Equal(t, attached, shown)
	liveGroups := listServerSecurityGroups(t, clients.compute, encodedServer)
	require.Len(t, liveGroups, 2)
	assert.ElementsMatch(t, []string{"default", custom.Name}, []string{liveGroups[0].Name, liveGroups[1].Name})

	_, err = servers.Get(ctx, clients.compute, serverID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	stale, err := servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
	rawAddresses, ok := stale.Addresses[label].([]any)
	require.True(t, ok)
	assert.Len(t, rawAddresses, 1)
	assert.Equal(t, []map[string]any{{"name": "default"}}, stale.SecurityGroups)
}

func TestComputeEncodedNetworkPathsPreserveLookupAndAuthentication(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "network-boundaries", fixtureImageID)
	interfaces := listInterfaces(t, clients.compute, serverID)
	require.Len(t, interfaces, 1)
	portID := interfaces[0].PortID
	encodedServer := strings.Replace(serverID, "-", "%2D", 1)
	encodedPort := strings.Replace(portID, "-", "%2D", 1)
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prefix := computePath + "/servers/"
	for _, suffix := range []string{"/ips", "/ips/fixture-network", "/os-interface", "/os-interface/" + portID, "/os-security-groups"} {
		status, _, baseline := request(t, instance, http.MethodGet, prefix+serverID+suffix, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", baseline)
		status, _, body := request(t, instance, http.MethodGet, prefix+encodedServer+suffix, "", auth)
		if assert.Equal(t, http.StatusOK, status, "%s", body) {
			assert.JSONEq(t, string(baseline), string(body))
		}
	}
	status, _, body := request(t, instance, http.MethodGet, prefix+serverID+"/os-interface/"+encodedPort, "", auth)
	assert.Equal(t, http.StatusOK, status, "%s", body)
	for _, path := range []string{
		prefix + strings.Replace(serverID, "-", "%252D", 1) + "/ips",
		prefix + "missing%2Dserver/os-interface",
		prefix + encodedServer + "/os-interface/" + strings.Replace(portID, "-", "%252D", 1),
		prefix + encodedServer + "/os-interface/missing%2Dport",
		prefix + encodedServer + "/ips/missing%2Dnetwork",
	} {
		status, _, body := request(t, instance, http.MethodGet, path, "", auth)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	}
	second := authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, denied := range []struct {
		token  string
		status int
	}{
		{"", http.StatusUnauthorized}, {"invalid", http.StatusUnauthorized},
		{second.Token(), http.StatusNotFound}, {unscoped.Token(), http.StatusForbidden},
	} {
		status, _, body := request(t, instance, http.MethodGet, prefix+encodedServer+"/os-interface/"+encodedPort,
			"", map[string]string{"X-Auth-Token": denied.token})
		assert.Equal(t, denied.status, status, "%s", body)
	}
}
