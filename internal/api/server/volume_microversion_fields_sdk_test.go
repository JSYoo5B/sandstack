package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

type forcedDeleteOpts struct {
	force string
}

func (o forcedDeleteOpts) ToVolumeDeleteQuery() (string, error) {
	return "?force=" + o.force, nil
}

func microversionVolumeClient(t *testing.T, provider *gophercloud.ProviderClient, microversion string) *gophercloud.ServiceClient {
	t.Helper()
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	client.Microversion = microversion
	return client
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L51-L73
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L106-L144
func TestGophercloudUpdatesVolumeMetadataWithETags(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	client := microversionVolumeClient(t, provider, "3.15")
	ctx := t.Context()
	collection := client.ServiceURL("volumes", fixtureVolumeID, "metadata")
	type envelope struct {
		Metadata map[string]string `json:"metadata"`
	}
	_, err := client.Put(ctx, collection, envelope{Metadata: map[string]string{"stage": "draft"}}, nil,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	var read envelope
	response, err := client.Get(ctx, collection, &read, nil)
	require.NoError(t, err)
	etag := response.Header.Get("Etag")
	require.NotEmpty(t, etag)

	var updated metadataItemEnvelope
	_, updateErr := client.Put(ctx, client.ServiceURL("volumes", fixtureVolumeID, "metadata", "stage"),
		metadataItemEnvelope{Meta: map[string]string{"stage": "ready"}}, &updated,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}, MoreHeaders: map[string]string{"If-Match": etag}})
	_, staleErr := client.Put(ctx, collection, envelope{Metadata: map[string]string{"stage": "stale"}}, nil,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}, MoreHeaders: map[string]string{"If-Match": etag}})
	volume, getErr := volumes.Get(ctx, client, fixtureVolumeID).Extract()

	assert.Equal(t, map[string]string{"stage": "draft"}, read.Metadata)
	require.NoError(t, updateErr)
	assert.Equal(t, map[string]string{"stage": "ready"}, updated.Meta)
	assert.True(t, gophercloud.ResponseCodeIs(staleErr, http.StatusPreconditionFailed), "%v", staleErr)
	require.NoError(t, getErr)
	assert.Equal(t, map[string]string{"stage": "ready"}, volume.Metadata)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L68-L95
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/volumes.py#L159-L169
func TestGophercloudDeletesVolumesWithForceByMicroversion(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	ctx := t.Context()
	legacy := microversionVolumeClient(t, provider, "3.22")
	current := microversionVolumeClient(t, provider, "3.23")
	created, err := volumes.Create(ctx, current, volumes.CreateOpts{Size: 1, Name: "unforced"}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	legacyErr := volumes.Delete(ctx, legacy, fixtureVolumeID, forcedDeleteOpts{force: "true"}).ExtractErr()
	forcedErr := volumes.Delete(ctx, current, fixtureVolumeID, forcedDeleteOpts{force: "true"}).ExtractErr()
	invalidErr := volumes.Delete(ctx, current, created.ID, forcedDeleteOpts{force: "maybe"}).ExtractErr()
	unforcedErr := volumes.Delete(ctx, current, created.ID, forcedDeleteOpts{force: "false"}).ExtractErr()
	_, fixtureErr := volumes.Get(ctx, current, fixtureVolumeID).Extract()
	_, deletedErr := volumes.Get(ctx, current, created.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(legacyErr, http.StatusBadRequest), "%v", legacyErr)
	assert.True(t, gophercloud.ResponseCodeIs(forcedErr, http.StatusForbidden), "%v", forcedErr)
	assert.True(t, gophercloud.ResponseCodeIs(invalidErr, http.StatusBadRequest), "%v", invalidErr)
	require.NoError(t, unforcedErr)
	assert.NoError(t, fixtureErr)
	assert.True(t, gophercloud.ResponseCodeIs(deletedErr, http.StatusNotFound), "%v", deletedErr)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L180-L187
func TestGophercloudReadsVolumeGroupFieldByMicroversion(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)

	for _, test := range []struct {
		microversion string
		group        bool
	}{
		{microversion: "3.12"},
		{microversion: "3.13", group: true},
		{microversion: "latest", group: true},
	} {
		t.Run(test.microversion, func(t *testing.T) {
			client := microversionVolumeClient(t, provider, test.microversion)
			ctx := t.Context()

			volume, err := volumes.Get(ctx, client, fixtureVolumeID).Extract()
			var group struct {
				GroupID json.RawMessage `json:"group_id"`
			}
			groupErr := volumes.Get(ctx, client, fixtureVolumeID).ExtractInto(&group)
			pages, listErr := volumes.List(client, nil).AllPages(ctx)

			require.NoError(t, err)
			assert.Equal(t, fixtureVolumeID, volume.ID)
			require.NoError(t, groupErr)
			if test.group {
				assert.JSONEq(t, "null", string(group.GroupID))
			} else {
				assert.Nil(t, group.GroupID)
			}
			require.NoError(t, listErr)
			listed, err := volumes.ExtractVolumes(pages)
			require.NoError(t, err)
			require.Len(t, listed, 1)
			assert.Equal(t, volume, &listed[0])
		})
	}
}
