package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/views/servers.py#L293-L318
func TestGophercloudObservesDiskConfigurationInLiveAndFrozenServerViews(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	foreign, err := openstack.NewComputeV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	baseline, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	require.Equal(t, servers.Manual, baseline.DiskConfig)
	assert.Equal(t, []servers.Server{*baseline}, listComputeServers(t, compute, ""))
	control := "/_sandstack/compute/servers/" + fixtureServerID
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	toggle := func(method, suffix string) {
		t.Helper()
		status, _, body := request(t, instance, method, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	toggle(http.MethodPut, "/stale-detail")
	rebuilt, err := servers.Rebuild(t.Context(), compute, fixtureServerID, servers.RebuildOpts{
		ImageRef: fixtureImageID, DiskConfig: servers.Auto,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, servers.Auto, rebuilt.DiskConfig)
	live := listComputeServers(t, compute, "")
	require.Len(t, live, 1)
	want := *baseline
	want.DiskConfig, want.Updated, want.LaunchedAt = servers.Auto, live[0].Updated, live[0].LaunchedAt
	assert.Equal(t, want, live[0])
	frozen, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, frozen)
	toggle(http.MethodPut, "/unavailable-detail")
	assert.Equal(t, live, listComputeServers(t, compute, ""))
	_, err = servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	frozen, err = servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, frozen)
	toggle(http.MethodDelete, "/stale-detail")
	for range 2 {
		current, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &live[0], current)
		assert.Equal(t, live, listComputeServers(t, compute, ""))
	}
	_, err = servers.Get(t.Context(), foreign, fixtureServerID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	for _, candidate := range listComputeServers(t, foreign, "") {
		assert.NotEqual(t, fixtureServerID, candidate.ID)
	}
}
