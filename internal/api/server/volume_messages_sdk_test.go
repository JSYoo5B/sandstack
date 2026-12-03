package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

func TestGophercloudServiceClientReadsEmptyVolumeMessages(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	client.Microversion = "3.5"
	var listed struct {
		Messages []map[string]any `json:"messages"`
	}

	_, listErr := client.Get(t.Context(), client.ServiceURL("messages")+"?limit=10&sort=created_at:asc", &listed, nil)
	_, showErr := client.Get(t.Context(), client.ServiceURL("messages", "missing-id"), nil, nil)
	_, deleteErr := client.Delete(t.Context(), client.ServiceURL("messages", "missing-id"), nil)

	require.NoError(t, listErr)
	assert.NotNil(t, listed.Messages)
	assert.Empty(t, listed.Messages)
	assert.True(t, gophercloud.ResponseCodeIs(showErr, http.StatusNotFound), "%v", showErr)
	assert.True(t, gophercloud.ResponseCodeIs(deleteErr, http.StatusNotFound), "%v", deleteErr)
}

func TestGophercloudServiceClientMessagesNeedMicroversion(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)

	_, listErr := client.Get(t.Context(), client.ServiceURL("messages"), nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(listErr, http.StatusNotFound), "%v", listErr)
}
