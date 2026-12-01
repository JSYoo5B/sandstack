package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unavailableNetworkDetailControl = "/_sandstack/network/networks/" + fixtureNetworkID + "/unavailable-detail"

func TestGophercloudRetriesNeutronDetailAfterOneTransientFailure(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	token := provider.Token()
	baseline, err := networks.Get(ctx, client, fixtureNetworkID).Extract()
	require.NoError(t, err)
	pages, err := networks.List(client, networks.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	before, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for range 2 {
		status, _, body := request(t, instance, http.MethodPut, unavailableNetworkDetailControl, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	detail := networksPath + "/" + fixtureNetworkID
	for _, rejected := range []struct {
		name   string
		path   string
		token  string
		status int
	}{
		{"invalid token", detail, "invalid-token", http.StatusUnauthorized},
		{"unsupported query", detail + "?fields=id", token, http.StatusBadRequest},
		{"foreign project", detail, second.Token(), http.StatusNotFound},
		{"unknown network", networksPath + "/" + missingNetworkMarker, token, http.StatusNotFound},
	} {
		t.Run(rejected.name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodGet, rejected.path, "",
				map[string]string{"X-Auth-Token": rejected.token})

			assert.Equal(t, rejected.status, status, "%s", body)
		})
	}
	other, err := networks.Get(ctx, client, externalNetworkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, externalNetworkID, other.ID)
	pages, err = networks.List(client, networks.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	during, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	assert.Equal(t, before, during)

	_, err = networks.Get(ctx, client, fixtureNetworkID).Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(ctx, client, fixtureNetworkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
	assert.Equal(t, token, provider.Token())
	repeated, err := networks.Get(ctx, client, fixtureNetworkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, repeated)
}

// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/exceptions/__init__.py#L80-L82
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/faults.py#L20-L30
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/api/api_common.py#L524-L536
func TestNeutronTransientDetailFailureWireAndControls(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	wrongAdmin := map[string]string{"X-SandStack-Admin-Token": provider.Token()}
	detail := networksPath + "/" + fixtureNetworkID
	status, _, body := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	baseline := string(body)

	status, _, body = request(t, instance, http.MethodPut, unavailableNetworkDetailControl, "", wrongAdmin)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, baseline, string(body))
	status, _, body = request(t, instance, http.MethodPut, unavailableNetworkDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodDelete, unavailableNetworkDetailControl, "", wrongAdmin)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	missingControl := "/_sandstack/network/networks/" + missingNetworkMarker + "/unavailable-detail"
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		status, _, body = request(t, instance, method, missingControl, "", admin)
		assert.Equal(t, http.StatusNotFound, status, "%s: %s", method, body)
	}

	status, headers, body := request(t, instance, http.MethodGet, detail, "", auth)

	requireJSON(t, headers)
	assert.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	assert.JSONEq(t, `{"NeutronError":{"type":"ServiceUnavailable","message":"The service is unavailable.","detail":""}}`,
		string(body))
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, baseline, string(body))

	status, _, body = request(t, instance, http.MethodPut, unavailableNetworkDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for range 2 {
		status, _, body = request(t, instance, http.MethodDelete, unavailableNetworkDetailControl, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, baseline, string(body))

	status, _, body = request(t, instance, http.MethodPut, unavailableNetworkDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	auth["X-Auth-Token"] = authenticate(t, instance).Token()
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, baseline, string(body))
}

func TestConcurrentNeutronDetailReadsConsumeOneTransientFailure(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	baseline, err := networks.Get(ctx, client, fixtureNetworkID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, unavailableNetworkDetailControl, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	type result struct {
		network *networks.Network
		err     error
	}
	const readers = 12
	start := make(chan struct{})
	results := make(chan result, readers)
	for range readers {
		go func() {
			<-start
			network, err := networks.Get(ctx, client, fixtureNetworkID).Extract()
			results <- result{network: network, err: err}
		}()
	}

	close(start)

	failures := 0
	for range readers {
		read := <-results
		if read.err != nil {
			assert.True(t, gophercloud.ResponseCodeIs(read.err, http.StatusServiceUnavailable), "%v", read.err)
			failures++
			continue
		}
		assert.Equal(t, baseline, read.network)
	}
	assert.Equal(t, 1, failures)
	recovered, err := networks.Get(ctx, client, fixtureNetworkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
}
