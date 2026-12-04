package server_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L200-L241
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L388-L445
func TestGophercloudPagesNovaSummaryAndDetailWithMarkers(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	var creationOrder []servers.Server
	for range 3 {
		id := bootImageServer(t, clients.compute, "paged-node", fixtureImageID)
		current, err := servers.Get(t.Context(), clients.compute, id).Extract()
		require.NoError(t, err)
		require.Equal(t, "ACTIVE", current.Status)
		if len(creationOrder) > 0 {
			require.False(t, current.Created.Before(creationOrder[len(creationOrder)-1].Created))
		}
		creationOrder = append(creationOrder, *current)
	}
	newest := slices.Clone(creationOrder)
	slices.Reverse(newest)
	list := func(t *testing.T, detailed bool, marker string) []servers.Server {
		t.Helper()
		opts := servers.ListOpts{Name: "^paged-node$", Status: "ACTIVE", Limit: 1, Marker: marker}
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
	for _, view := range []struct {
		name     string
		detailed bool
	}{{"summary", false}, {"detail", true}} {
		t.Run(view.name, func(t *testing.T) {
			assert.Equal(t, projection(newest, view.detailed), list(t, view.detailed, ""))
			assert.Equal(t, projection(newest[2:], view.detailed), list(t, view.detailed, newest[1].ID))
		})
	}
	if t.Failed() {
		return
	}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+newest[0].ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection(newest, detailed), list(t, detailed, ""))
	}
	_, err := servers.Get(t.Context(), clients.compute, newest[0].ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range creationOrder {
		current, err := servers.Get(t.Context(), clients.compute, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
