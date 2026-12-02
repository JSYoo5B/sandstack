package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/middleware/request_id.py#L26-L38
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/openstack/wsgi.py#L1361-L1372
// https://github.com/openstack/oslo.middleware/blob/a3f6844dc10d265bdd9643ffed59c0ef437ce887/oslo_middleware/request_id.py#L61-L79
func TestGophercloudRetainsDistinctCinderRequestIDsAcrossDetailRetry(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	seen := make(map[string]struct{})
	checkRequestID := func(headers http.Header) {
		t.Helper()
		values := headers.Values("X-Openstack-Request-Id")
		require.Len(t, values, 1)
		id := values[0]
		aliases := headers.Values("X-Compute-Request-Id")
		require.Len(t, aliases, 1)
		assert.Equal(t, id, aliases[0])
		assert.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, id)
		_, duplicate := seen[id]
		assert.False(t, duplicate, "each request must have a fresh diagnostic ID: %s", id)
		seen[id] = struct{}{}
	}
	result := volumes.Get(t.Context(), client, fixtureVolumeID)
	baseline, err := result.Extract()
	require.NoError(t, err)
	checkRequestID(result.Header)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+fixtureVolumeID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	failed := volumes.Get(t.Context(), client, fixtureVolumeID)
	_, err = failed.Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	checkRequestID(failed.Header)
	for range 3 {
		retry := volumes.Get(t.Context(), client, fixtureVolumeID)
		current, err := retry.Extract()
		require.NoError(t, err)
		checkRequestID(retry.Header)
		assert.Equal(t, baseline, current)
	}
	assert.Len(t, seen, 5)
}
