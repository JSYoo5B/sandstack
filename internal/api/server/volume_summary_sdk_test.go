package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

type volumeSummary struct {
	TotalCount int                  `json:"total_count"`
	TotalSize  int                  `json:"total_size"`
	Metadata   *map[string][]string `json:"metadata"`
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L223-L245
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L51-L66
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2757-L2804
func TestGophercloudSummarizesVolumesByMicroversion(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	for _, opts := range []volumes.CreateOpts{
		{Size: 2, Metadata: map[string]string{"tier": "gold", "env": "prod"}},
		{Size: 4, Metadata: map[string]string{"tier": "bronze", "env": "prod"}},
	} {
		_, err := volumes.Create(ctx, storage, opts, nil).Extract()
		require.NoError(t, err)
	}
	summarize := func(microversion string) (volumeSummary, error) {
		storage.Microversion = microversion
		var body struct {
			Summary volumeSummary `json:"volume-summary"`
		}
		_, err := storage.Get(ctx, storage.ServiceURL("volumes", "summary"), &body, nil)
		return body.Summary, err
	}

	_, below := summarize("3.11")
	plain, plainErr := summarize("3.12")
	withMetadata, metadataErr := summarize("3.36")
	latest, latestErr := summarize("latest")

	assert.True(t, gophercloud.ResponseCodeIs(below, http.StatusNotFound), "%v", below)
	require.NoError(t, plainErr)
	assert.Equal(t, volumeSummary{TotalCount: 3, TotalSize: 7}, plain)
	require.NoError(t, metadataErr)
	metadata := map[string][]string{"tier": {"bronze", "gold"}, "env": {"prod"}}
	assert.Equal(t, volumeSummary{TotalCount: 3, TotalSize: 7, Metadata: &metadata}, withMetadata)
	require.NoError(t, latestErr)
	assert.Equal(t, withMetadata, latest)
}
