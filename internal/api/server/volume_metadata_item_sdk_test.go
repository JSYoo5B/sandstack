package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type metadataItemEnvelope struct {
	Meta map[string]string `json:"meta"`
}

type metadataItemClient struct {
	t      *testing.T
	client *gophercloud.ServiceClient
	path   []string
}

func (c metadataItemClient) url(key string) string {
	return c.client.ServiceURL(append(append([]string{}, c.path...), "metadata", key)...)
}

func (c metadataItemClient) get(key string) (map[string]string, error) {
	var result metadataItemEnvelope
	_, err := c.client.Get(c.t.Context(), c.url(key), &result, nil)
	return result.Meta, err
}

func (c metadataItemClient) put(key, value string) map[string]string {
	c.t.Helper()
	var result metadataItemEnvelope
	response, err := c.client.Put(c.t.Context(), c.url(key), metadataItemEnvelope{Meta: map[string]string{key: value}},
		&result, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(c.t, err)
	requireJSON(c.t, response.Header)
	return result.Meta
}

func (c metadataItemClient) delete(key string) error {
	_, err := c.client.Delete(c.t.Context(), c.url(key), &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	return err
}

func (c metadataItemClient) collection() map[string]string {
	c.t.Helper()
	var result struct {
		Metadata map[string]string `json:"metadata"`
	}
	_, err := c.client.Get(c.t.Context(), c.client.ServiceURL(append(append([]string{}, c.path...), "metadata")...),
		&result, nil)
	require.NoError(c.t, err)
	return result.Metadata
}

func TestGophercloudManagesSingleVolumeMetadataKeys(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	items := metadataItemClient{t: t, client: client, path: []string{"volumes", fixtureVolumeID}}
	seed := map[string]string{"team/owner": "storage", "stage": "draft"}
	_, err = client.Put(ctx, client.ServiceURL("volumes", fixtureVolumeID, "metadata"),
		map[string]map[string]string{"metadata": seed}, nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	baseline, err := volumes.Get(ctx, client, fixtureVolumeID).Extract()
	require.NoError(t, err)
	require.Equal(t, seed, baseline.Metadata)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+fixtureVolumeID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	shown, showErr := items.get("stage")
	updated := items.put("stage", "ready")
	added := items.put("release:tag", "")
	deleteErr := items.delete("stage")
	_, missingErr := items.get("stage")
	repeatErr := items.delete("stage")

	require.NoError(t, showErr)
	assert.Equal(t, map[string]string{"stage": "draft"}, shown)
	assert.Equal(t, map[string]string{"stage": "ready"}, updated)
	assert.Equal(t, map[string]string{"release:tag": ""}, added)
	require.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "%v", missingErr)
	assert.True(t, gophercloud.ResponseCodeIs(repeatErr, http.StatusNotFound), "%v", repeatErr)
	want := map[string]string{"team/owner": "storage", "release:tag": ""}
	assert.Equal(t, want, items.collection())
	_, err = volumes.Get(ctx, client, fixtureVolumeID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	detail, err := volumes.Get(ctx, client, fixtureVolumeID).Extract()
	require.NoError(t, err)
	expected := *baseline
	expected.Metadata = want
	assert.Equal(t, &expected, detail)
}

func TestGophercloudManagesSingleSnapshotMetadataKeys(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	created, err := snapshots.Create(ctx, client, snapshots.CreateOpts{
		VolumeID: fixtureVolumeID, Name: "metadata-items",
		Metadata: map[string]string{"source/key": "kept", "stage": "draft"},
	}).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, snapshotControlPath(created.ID, "complete-create"), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	baseline, err := snapshots.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	require.Equal(t, "available", baseline.Status)
	items := metadataItemClient{t: t, client: client, path: []string{"snapshots", created.ID}}

	shown, showErr := items.get("stage")
	updated := items.put("stage", "ready")
	added := items.put("release.tag", "v1")
	deleteErr := items.delete("stage")
	_, missingErr := items.get("stage")

	require.NoError(t, showErr)
	assert.Equal(t, map[string]string{"stage": "draft"}, shown)
	assert.Equal(t, map[string]string{"stage": "ready"}, updated)
	assert.Equal(t, map[string]string{"release.tag": "v1"}, added)
	require.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "%v", missingErr)
	want := *baseline
	want.Metadata = map[string]string{"source/key": "kept", "release.tag": "v1"}
	assert.Equal(t, want.Metadata, items.collection())
	detail, err := snapshots.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &want, detail)
}
