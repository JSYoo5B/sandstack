package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudCorrelatesResponseIDsWithSandStackRequestJournal(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne"}
	compute, err := openstack.NewComputeV2(provider, endpoint)
	require.NoError(t, err)
	storage, err := openstack.NewBlockStorageV3(provider, endpoint)
	require.NoError(t, err)
	network, err := openstack.NewNetworkV2(provider, endpoint)
	require.NoError(t, err)
	image := imageClients(t, provider)[0]
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	type observation struct {
		id, route string
		status    int
	}
	var observed []observation
	for _, service := range []struct {
		name, route, control string
		get                  func() (http.Header, any, error)
	}{
		{"Nova", computePath + "/{projectID}/servers/{serverID}",
			"/_sandstack/compute/servers/" + fixtureServerID + "/unavailable-detail",
			func() (http.Header, any, error) {
				result := servers.Get(t.Context(), compute, fixtureServerID)
				value, err := result.Extract()
				return result.Header, value, err
			}},
		{"Glance", imagesPath + "/{imageID}",
			"/_sandstack/image/images/" + fixtureImageID + "/unavailable-detail",
			func() (http.Header, any, error) {
				result := images.Get(t.Context(), image, fixtureImageID)
				value, err := result.Extract()
				return result.Header, value, err
			}},
		{"Cinder", volumePath + "/{projectID}/volumes/{volumeID}",
			"/_sandstack/volume/volumes/" + fixtureVolumeID + "/unavailable-detail",
			func() (http.Header, any, error) {
				result := volumes.Get(t.Context(), storage, fixtureVolumeID)
				value, err := result.Extract()
				return result.Header, value, err
			}},
		{"Neutron", networksPath + "/{networkID}", unavailableNetworkDetailControl,
			func() (http.Header, any, error) {
				result := networks.Get(t.Context(), network, fixtureNetworkID)
				value, err := result.Extract()
				return result.Header, value, err
			}},
	} {
		t.Run(service.name, func(t *testing.T) {
			capture := func(headers http.Header, status int) {
				values := headers.Values("X-Openstack-Request-Id")
				require.Len(t, values, 1)
				assert.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, values[0])
				observed = append(observed, observation{values[0], service.route, status})
			}
			headers, baseline, err := service.get()
			require.NoError(t, err)
			capture(headers, http.StatusOK)
			status, _, body := request(t, instance, http.MethodPut, service.control, "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			headers, _, err = service.get()
			require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
			capture(headers, http.StatusServiceUnavailable)
			headers, retried, err := service.get()
			require.NoError(t, err)
			capture(headers, http.StatusOK)
			assert.Equal(t, baseline, retried)
		})
	}
	type entry struct {
		Sequence  uint64 `json:"sequence"`
		Method    string `json:"method"`
		Route     string `json:"route"`
		Status    int    `json:"status"`
		RequestID string `json:"request_id"`
	}
	readJournal := func() []entry {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, "/_sandstack/requests", "", admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var journal struct {
			Requests []entry `json:"requests"`
		}
		require.NoError(t, json.Unmarshal(body, &journal))
		return journal.Requests
	}
	entries := readJournal()
	require.Len(t, observed, 12)
	var previous uint64
	seen := make(map[string]bool)
	for _, expected := range observed {
		assert.False(t, seen[expected.id], "response IDs must be unique")
		seen[expected.id] = true
		var matches []entry
		for _, actual := range entries {
			if actual.RequestID == expected.id {
				matches = append(matches, actual)
			}
		}
		require.Len(t, matches, 1, "journal must correlate response %s", expected.id)
		actual := matches[0]
		assert.Equal(t, http.MethodGet, actual.Method)
		assert.Equal(t, expected.route, actual.Route)
		assert.Equal(t, expected.status, actual.Status)
		assert.Greater(t, actual.Sequence, previous)
		previous = actual.Sequence
	}
	assert.Equal(t, entries, readJournal(), "admin journal reads must not record themselves")
}
