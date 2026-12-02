package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudRetainsDistinctGlanceRequestIDsAcrossDetailRetry(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	seen := make(map[string]struct{})
	checkRequestID := func(headers http.Header) {
		t.Helper()
		values := headers.Values("X-Openstack-Request-Id")
		require.Len(t, values, 1)
		id := values[0]
		assert.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, id)
		_, duplicate := seen[id]
		assert.False(t, duplicate, "each request must have a fresh diagnostic ID: %s", id)
		seen[id] = struct{}{}
	}
	result := images.Get(t.Context(), client, fixtureImageID)
	baseline, err := result.Extract()
	require.NoError(t, err)
	checkRequestID(result.Header)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+fixtureImageID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	failed := images.Get(t.Context(), client, fixtureImageID)
	_, err = failed.Extract()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	checkRequestID(failed.Header)
	for range 3 {
		retry := images.Get(t.Context(), client, fixtureImageID)
		current, err := retry.Extract()
		require.NoError(t, err)
		checkRequestID(retry.Header)
		assert.Equal(t, baseline, current)
	}
	assert.Len(t, seen, 5)
}
