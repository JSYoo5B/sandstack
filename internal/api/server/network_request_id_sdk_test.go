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

// https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/etc/neutron/api-paste.ini#L9-L18
// https://github.com/openstack/oslo.middleware/blob/a3f6844dc10d265bdd9643ffed59c0ef437ce887/oslo_middleware/request_id.py#L49-L79
func TestGophercloudRetainsDistinctNeutronRequestIDsAcrossDetailRetry(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	seen := make(map[string]struct{})
	checkRequestID := func(headers http.Header) {
		t.Helper()
		values := headers.Values("X-Openstack-Request-Id")
		require.Len(t, values, 1)
		assert.Empty(t, headers.Values("X-Compute-Request-Id"))
		id := values[0]
		assert.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, id)
		_, duplicate := seen[id]
		assert.False(t, duplicate, "each request must have a fresh diagnostic ID: %s", id)
		seen[id] = struct{}{}
	}
	result := networks.Get(t.Context(), client, fixtureNetworkID)
	baseline, err := result.Extract()
	require.NoError(t, err)
	checkRequestID(result.Header)
	status, _, body := request(t, instance, http.MethodPut, unavailableNetworkDetailControl, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	failed := networks.Get(t.Context(), client, fixtureNetworkID)
	_, err = failed.Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	checkRequestID(failed.Header)
	for range 3 {
		retry := networks.Get(t.Context(), client, fixtureNetworkID)
		current, err := retry.Extract()
		require.NoError(t, err)
		checkRequestID(retry.Header)
		assert.Equal(t, baseline, current)
	}
	assert.Len(t, seen, 5)
}
