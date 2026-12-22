package server_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/db/main/api.py#L1608-L1631
func TestGophercloudPollsUpdatedActiveServersWithInclusiveChangesSince(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	create := func(name string) servers.Server {
		t.Helper()
		waitForNextSecond()
		id := bootImageServer(t, clients.compute, name, fixtureImageID)
		current, err := servers.Get(t.Context(), clients.compute, id).Extract()
		require.NoError(t, err)
		return *current
	}
	a, b, c := create("since-list-a"), create("since-list-b"), create("since-list-c")
	require.True(t, a.Created.Before(b.Created))
	require.True(t, b.Created.Before(c.Created))
	require.True(t, a.Updated.Before(b.Updated))
	require.True(t, b.Updated.Before(c.Updated))
	list := func(t *testing.T, detailed bool, checkpoint string) []servers.Server {
		t.Helper()
		opts := servers.ListOpts{ChangesSince: checkpoint, Name: "^since-list-", Status: "ACTIVE", Limit: 1}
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
		assert.Equal(t, projection([]servers.Server{c}, detailed), list(t, detailed, c.Updated.Format(time.RFC3339Nano)))
	}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+b.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection([]servers.Server{c, b, a}, detailed),
			list(t, detailed, a.Updated.Format(time.RFC3339Nano)))
	}
	checkpoint := c.Updated.UTC().Add(time.Second)
	waitForNextSecond()
	_, err := servers.Update(t.Context(), clients.compute, a.ID, servers.UpdateOpts{Name: "since-list-renamed"}).Extract()
	require.NoError(t, err)
	updated, err := servers.Get(t.Context(), clients.compute, a.ID).Extract()
	require.NoError(t, err)
	require.False(t, updated.Updated.Before(checkpoint))
	want := a
	want.Name, want.Updated = "since-list-renamed", updated.Updated
	assert.Equal(t, &want, updated)
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection([]servers.Server{*updated}, detailed),
			list(t, detailed, checkpoint.Format(time.RFC3339Nano)))
		offsetCheckpoint := checkpoint.In(time.FixedZone("UTC+09", 9*60*60)).Format(time.RFC3339Nano)
		assert.Equal(t, projection([]servers.Server{*updated}, detailed), list(t, detailed, offsetCheckpoint))
		assert.Empty(t, list(t, detailed, updated.Updated.Add(24*time.Hour).Format(time.RFC3339Nano)))
		// Updated a remains last because the page order still follows creation.
		assert.Equal(t, projection([]servers.Server{c, b, *updated}, detailed),
			list(t, detailed, a.Updated.Format(time.RFC3339Nano)))
	}
	_, err = servers.Get(t.Context(), clients.compute, b.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range []servers.Server{b, c} {
		current, err := servers.Get(t.Context(), clients.compute, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}

func waitForNextSecond() {
	next := time.Now().Truncate(time.Second).Add(time.Second)
	for time.Now().Before(next) {
		time.Sleep(time.Until(next))
	}
}
