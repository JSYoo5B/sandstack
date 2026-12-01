package server_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/ips.py#L37-L64
func TestGophercloudReadsLiveNovaAddressesDuringDetailFaults(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	clients := newBootClients(t, instance)
	ctx := t.Context()
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "address-reader", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: resources.portID}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	readAddresses := func() map[string][]servers.Address {
		t.Helper()
		pages, err := servers.ListAddresses(clients.compute, created.ID).AllPages(ctx)
		require.NoError(t, err)
		addresses, err := servers.ExtractAddresses(pages)
		require.NoError(t, err)
		return addresses
	}
	fixed := servers.Address{Version: 4, Address: resources.fixedIP}
	assert.Equal(t, map[string][]servers.Address{"router-network": {fixed}}, readAddresses())
	control := "/_sandstack/compute/servers/" + created.ID
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for _, suffix := range []string{"/stale-detail", "/fault", "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	floatingIP, err := floatingips.Create(ctx, clients.network, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID,
	}).Extract()
	require.NoError(t, err)
	floating := servers.Address{Version: 4, Address: floatingIP.FloatingIP}

	addresses := readAddresses()
	pages, err := servers.ListAddressesByNetwork(clients.compute, created.ID, "router-network").AllPages(ctx)
	require.NoError(t, err)
	byNetwork, err := servers.ExtractNetworkAddresses(pages)
	require.NoError(t, err)

	assert.Equal(t, map[string][]servers.Address{"router-network": {fixed, floating}}, addresses)
	assert.Equal(t, []servers.Address{fixed, floating}, byNetwork)
	_, err = servers.Get(ctx, clients.compute, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	staleDetail, err := servers.Get(ctx, clients.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", staleDetail.Status)
	current := listComputeServers(t, clients.compute, "ERROR")
	require.Len(t, current, 1)
	assert.Equal(t, created.ID, current[0].ID)
	empty := ""
	_, err = floatingips.Update(ctx, clients.network, floatingIP.ID, floatingips.UpdateOpts{PortID: &empty}).Extract()
	require.NoError(t, err)

	assert.Equal(t, map[string][]servers.Address{"router-network": {fixed}}, readAddresses())
}

// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/views/ips.py#L28-L55
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/common.py#L292-L327
func TestNovaStandaloneAddressWireAndOwnership(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	resources := createFloatingIPResources(t, primary)
	clients := newBootClients(t, instance)
	ctx := t.Context()
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/compute/hold-builds", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "building-addresses", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: resources.portID}},
	}, nil).Extract()
	require.NoError(t, err)
	building, err := servers.Get(ctx, clients.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "BUILD", building.Status)
	assert.Empty(t, building.Addresses)
	auth := map[string]string{"X-Auth-Token": primary.Token()}
	address := fmt.Sprintf(`{"version":4,"addr":%q}`, resources.fixedIP)
	network := `{"router-network":[` + address + `]}`
	for _, prefix := range []string{computePath, computePath + "/" + tokenProjectID(t, primary)} {
		path := prefix + "/servers/" + created.ID + "/ips"
		for _, query := range []string{"", "?ignored=1&ignored=2"} {
			status, headers, body := request(t, instance, http.MethodGet, path+query, "", auth)
			networkStatus, networkHeaders, networkBody := request(t, instance, http.MethodGet,
				path+"/router-network"+query, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, "compute 2.1", headers.Get("OpenStack-API-Version"))
			assert.Equal(t, "2.1", headers.Get("X-OpenStack-Nova-API-Version"))
			assert.JSONEq(t, `{"addresses":`+network+`}`, string(body))
			require.Equal(t, http.StatusOK, networkStatus, "%s", networkBody)
			requireJSON(t, networkHeaders)
			assert.JSONEq(t, network, string(networkBody))
		}
		status, _, body := request(t, instance, http.MethodGet, path+"/%72outer-network", "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, network, string(body))
		status, headers, body := request(t, instance, http.MethodGet, path+"/unknown-network", "", auth)
		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
		assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Instance is not a member of specified network"}}`, string(body))
		for _, headers := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
			status, responseHeaders, body := request(t, instance, http.MethodGet, path, "", headers)
			requireNovaFault(t, http.StatusUnauthorized, "unauthorized", status, responseHeaders, body)
		}
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, denied := range []struct {
		path, token, kind string
		status            int
	}{
		{
			path:  computePath + "/servers/" + missingNetworkMarker + "/ips",
			token: primary.Token(), kind: "itemNotFound", status: http.StatusNotFound,
		},
		{
			path:  computePath + "/servers/" + missingNetworkMarker + "/ips/router-network",
			token: primary.Token(), kind: "itemNotFound", status: http.StatusNotFound,
		},
		{
			path:  computePath + "/" + tokenProjectID(t, second) + "/servers/" + created.ID + "/ips",
			token: second.Token(), kind: "itemNotFound", status: http.StatusNotFound,
		},
		{
			path:  computePath + "/servers/" + created.ID + "/ips/router-network",
			token: second.Token(), kind: "itemNotFound", status: http.StatusNotFound,
		},
		{
			path:  computePath + "/servers/" + created.ID + "/ips",
			token: unscoped.Token(), kind: "forbidden", status: http.StatusForbidden,
		},
	} {
		status, headers, body := request(t, instance, http.MethodGet, denied.path, "",
			map[string]string{"X-Auth-Token": denied.token})

		requireNovaFault(t, denied.status, denied.kind, status, headers, body)
	}
	label := "private %2B + ready"
	_, err = networks.Update(ctx, resources.service, resources.networkID, networks.UpdateOpts{Name: &label}).Extract()
	require.NoError(t, err)
	path := computePath + "/servers/" + created.ID + "/ips/"

	status, headers, body := request(t, instance, http.MethodGet, path+url.PathEscape(label), "", auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, fmt.Sprintf(`{%q:[%s]}`, label, address), string(body))
	status, headers, body = request(t, instance, http.MethodGet, path+url.PathEscape("private + + ready"), "", auth)
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
}
