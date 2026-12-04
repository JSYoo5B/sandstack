package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3140-L3162
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/db/main/api.py#L1826-L1838
func TestGophercloudFiltersServerImageAndObservesRebuildMembership(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	imageClient := imageClients(t, clients.compute.ProviderClient)[0]
	private := images.ImageVisibilityPrivate
	image, err := images.Create(t.Context(), imageClient, images.CreateOpts{
		Name: "second server source", Visibility: &private, ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, imagedata.Upload(t.Context(), imageClient, image.ID, strings.NewReader(qcow2Text("second image data"))).ExtractErr())
	create := func(name, imageID string) servers.Server {
		t.Helper()
		id := bootImageServer(t, clients.compute, name, imageID)
		current, err := servers.Get(t.Context(), clients.compute, id).Extract()
		require.NoError(t, err)
		return *current
	}
	a := create("image-list-a", fixtureImageID)
	b := create("image-list-b", fixtureImageID)
	c := create("image-list-c", image.ID)
	require.False(t, b.Created.Before(a.Created))
	require.False(t, c.Created.Before(b.Created))
	list := func(t *testing.T, detailed bool, imageID string) []servers.Server {
		t.Helper()
		opts := servers.ListOpts{Image: imageID, Name: "^image-list-", Status: "ACTIVE", Limit: 1}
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
		assert.Equal(t, projection([]servers.Server{b, a}, detailed), list(t, detailed, fixtureImageID))
		assert.Equal(t, projection([]servers.Server{c}, detailed), list(t, detailed, image.ID))
		assert.Empty(t, list(t, detailed, "00000000-0000-4000-8000-000000000000"))
	}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+b.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection([]servers.Server{b, a}, detailed), list(t, detailed, fixtureImageID))
	}
	_, err = servers.Rebuild(t.Context(), clients.compute, a.ID, servers.RebuildOpts{ImageRef: image.ID}).Extract()
	require.NoError(t, err)
	rebuilt, err := servers.Get(t.Context(), clients.compute, a.ID).Extract()
	require.NoError(t, err)
	want := a
	want.Image, want.Updated, want.LaunchedAt = rebuilt.Image, rebuilt.Updated, rebuilt.LaunchedAt
	assert.Equal(t, &want, rebuilt)
	assert.Equal(t, image.ID, rebuilt.Image["id"])
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection([]servers.Server{b}, detailed), list(t, detailed, fixtureImageID))
		// Rebuild updates a, but its older creation time keeps it behind c.
		assert.Equal(t, projection([]servers.Server{c, *rebuilt}, detailed), list(t, detailed, image.ID))
	}
	_, err = servers.Get(t.Context(), clients.compute, b.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range []servers.Server{b, c} {
		current, err := servers.Get(t.Context(), clients.compute, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
