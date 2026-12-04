package server_test

import (
	"context"
	"maps"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	networkextensions "github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3174-L3206
// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/plugins/ml2/plugin.py#L2617-L2629
func TestGophercloudFiltersLiveServerIPSubstringsAcrossPortUpdate(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	capability, err := networkextensions.Get(t.Context(), clients.network, "ip-substring-filtering").Extract()
	require.NoError(t, err)
	require.Equal(t, "ip-substring-filtering", capability.Alias)
	create := func(name, address string) (servers.Server, ports.Port) {
		t.Helper()
		port, err := ports.Create(t.Context(), clients.network, ports.CreateOpts{
			NetworkID: fixtureNetworkID, FixedIPs: []ports.IP{{IPAddress: address}},
		}).Extract()
		require.NoError(t, err)
		created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
			Name: name, ImageRef: fixtureImageID, FlavorRef: "1", Networks: []servers.Network{{Port: port.ID}},
		}, nil).Extract()
		require.NoError(t, err)
		waitForServer(t, clients.compute, created.ID, "ACTIVE")
		server, err := servers.Get(t.Context(), clients.compute, created.ID).Extract()
		require.NoError(t, err)
		bound, err := ports.Get(t.Context(), clients.network, port.ID).Extract()
		require.NoError(t, err)
		require.Len(t, bound.FixedIPs, 1)
		require.Equal(t, address, bound.FixedIPs[0].IPAddress)
		require.Equal(t, server.ID, bound.DeviceID)
		return *server, *bound
	}
	a, aPort := create("ip-list-a", "10.20.0.20")
	b, bPort := create("ip-list-b", "10.20.0.21")
	require.False(t, b.Created.Before(a.Created))
	options := func(ip string) servers.ListOpts {
		return servers.ListOpts{IP: ip, Name: "^ip-list-", Status: "ACTIVE", Limit: 1}
	}
	list := func(t *testing.T, detailed bool, ip string) []servers.Server {
		t.Helper()
		pager := servers.ListSimple(clients.compute, options(ip))
		if detailed {
			pager = servers.List(clients.compute, options(ip))
		}
		pages, err := pager.AllPages(t.Context())
		require.NoError(t, err)
		found, err := servers.ExtractServers(pages)
		require.NoError(t, err)
		return found
	}
	projection := func(records []servers.Server, detailed bool) []servers.Server {
		if detailed {
			return records
		}
		result := make([]servers.Server, len(records))
		for i, record := range records {
			result[i] = servers.Server{ID: record.ID, Name: record.Name, Links: record.Links}
		}
		return result
	}
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection([]servers.Server{b, a}, detailed), list(t, detailed, "10.20.0.2"))
		assert.Equal(t, projection([]servers.Server{a}, detailed), list(t, detailed, "10.20.0.20"))
		assert.Equal(t, projection([]servers.Server{a}, detailed), list(t, detailed, ".0.20"))
		assert.Empty(t, list(t, detailed, "^10.20.0.20$"))
	}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+a.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	var selected servers.Server
	callbacks := 0
	err = servers.List(clients.compute, options("10.20.0.20")).EachPage(
		t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
			callbacks++
			found, err := servers.ExtractServers(page)
			require.NoError(t, err)
			require.Len(t, found, 1)
			selected = found[0]
			assert.Equal(t, a, selected)
			return false, nil
		})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.NotEmpty(t, selected.ID)
	_, err = servers.Update(t.Context(), clients.compute, selected.ID, servers.UpdateOpts{Name: "ip-list-renamed"}).Extract()
	require.NoError(t, err)
	renamed := list(t, true, "10.20.0.20")
	require.Len(t, renamed, 1)
	want := a
	want.Name, want.Updated = "ip-list-renamed", renamed[0].Updated
	assert.Equal(t, want, renamed[0])
	newFixed := []ports.IP{{SubnetID: aPort.FixedIPs[0].SubnetID, IPAddress: "10.20.0.30"}}
	updatedPort, err := ports.Update(t.Context(), clients.network, aPort.ID, ports.UpdateOpts{FixedIPs: newFixed}).Extract()
	require.NoError(t, err)
	wantPort := aPort
	wantPort.FixedIPs, wantPort.UpdatedAt = newFixed, updatedPort.UpdatedAt
	assert.Equal(t, withoutRevisionState(&wantPort), withoutRevisionState(updatedPort))
	addresses, ok := want.Addresses["fixture-network"].([]any)
	require.True(t, ok)
	require.Len(t, addresses, 1)
	address, ok := addresses[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "10.20.0.20", address["addr"])
	newAddress := maps.Clone(address)
	newAddress["addr"] = "10.20.0.30"
	want.Addresses = maps.Clone(want.Addresses)
	want.Addresses["fixture-network"] = []any{newAddress}
	for _, detailed := range []bool{false, true} {
		assert.Empty(t, list(t, detailed, "10.20.0.20"))
		assert.Equal(t, projection([]servers.Server{want}, detailed), list(t, detailed, "10.20.0.30"))
		assert.Equal(t, projection([]servers.Server{b}, detailed), list(t, detailed, "10.20.0.2"))
		assert.Equal(t, projection([]servers.Server{b, want}, detailed), list(t, detailed, "10.20.0."))
	}
	_, err = servers.Get(t.Context(), clients.compute, selected.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := servers.Get(t.Context(), clients.compute, selected.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &want, recovered)
	other, err := servers.Get(t.Context(), clients.compute, b.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &b, other)
	otherPort, err := ports.Get(t.Context(), clients.network, bPort.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &bPort, otherPort)
}
