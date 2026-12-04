package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3131-L3133
func TestGophercloudFiltersServerFlavorAndObservesConfirmedResize(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	create := func(name, flavorID string) servers.Server {
		t.Helper()
		created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
			Name: name, ImageRef: fixtureImageID, FlavorRef: flavorID,
		}, nil).Extract()
		require.NoError(t, err)
		waitForServer(t, clients.compute, created.ID, "ACTIVE")
		current, err := servers.Get(t.Context(), clients.compute, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	a, b := create("flavor-list-a", "1"), create("flavor-list-b", "1")
	c := create("flavor-list-c", "2")
	require.False(t, b.Created.Before(a.Created))
	require.False(t, c.Created.Before(b.Created))
	list := func(t *testing.T, detailed bool, flavorID string) []servers.Server {
		t.Helper()
		opts := servers.ListOpts{Flavor: flavorID, Name: "^flavor-list-", Status: "ACTIVE", Limit: 1}
		pager := servers.ListSimple(clients.compute, opts)
		if detailed {
			pager = servers.List(clients.compute, opts)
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
		assert.Equal(t, projection([]servers.Server{b, a}, detailed), list(t, detailed, "1"))
		assert.Equal(t, projection([]servers.Server{c}, detailed), list(t, detailed, "2"))
		assert.Empty(t, list(t, detailed, "unknown-flavor"))
	}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+b.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection([]servers.Server{b, a}, detailed), list(t, detailed, "1"))
	}
	require.NoError(t, servers.Resize(t.Context(), clients.compute, a.ID, servers.ResizeOpts{FlavorRef: "2"}).ExtractErr())
	waitForServer(t, clients.compute, a.ID, "VERIFY_RESIZE")
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection([]servers.Server{b}, detailed), list(t, detailed, "1"))
		assert.Equal(t, projection([]servers.Server{c}, detailed), list(t, detailed, "2"))
	}
	require.NoError(t, servers.ConfirmResize(t.Context(), clients.compute, a.ID).ExtractErr())
	waitForServer(t, clients.compute, a.ID, "ACTIVE")
	confirmed, err := servers.Get(t.Context(), clients.compute, a.ID).Extract()
	require.NoError(t, err)
	want := a
	want.Flavor, want.Updated, want.LaunchedAt = confirmed.Flavor, confirmed.Updated, confirmed.LaunchedAt
	assert.Equal(t, &want, confirmed)
	assert.Equal(t, "2", confirmed.Flavor["id"])
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection([]servers.Server{b}, detailed), list(t, detailed, "1"))
		// Confirming resize preserves a's creation time despite its later update.
		assert.Equal(t, projection([]servers.Server{c, *confirmed}, detailed), list(t, detailed, "2"))
	}
	_, err = servers.Get(t.Context(), clients.compute, b.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range []servers.Server{b, c} {
		current, err := servers.Get(t.Context(), clients.compute, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
