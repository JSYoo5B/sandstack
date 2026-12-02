package server_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L174-L177
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
func TestGophercloudSelectsNameSortedVolumesAcrossAttachmentChanges(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne"}
	storage, err := openstack.NewBlockStorageV3(provider, endpoint)
	require.NoError(t, err)
	compute, err := openstack.NewComputeV2(provider, endpoint)
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	pool := map[string]string{"pool": "name sorting"}
	create := func(name string) volumes.Volume {
		t.Helper()
		created, err := volumes.Create(t.Context(), storage, volumes.CreateOpts{
			Name: name, Size: 1, Metadata: pool,
		}, nil).Extract()
		require.NoError(t, err)
		status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		current, err := volumes.Get(t.Context(), storage, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	zulu, alphaFirst := create("zulu"), create("alpha")
	bravo, alphaLater := create("bravo"), create("alpha")
	require.True(t, alphaFirst.CreatedAt.Before(alphaLater.CreatedAt))
	opts := volumes.ListOpts{Metadata: pool, Status: "available", Sort: "name:asc", Limit: 1}
	list := func(options volumes.ListOpts) []volumes.Volume {
		t.Helper()
		pages, err := volumes.List(storage, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := volumes.ExtractVolumes(pages)
		require.NoError(t, err)
		return found
	}
	first := func(expected volumes.Volume) {
		t.Helper()
		callbacks := 0
		err := volumes.List(storage, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
			callbacks++
			found, err := volumes.ExtractVolumes(page)
			require.NoError(t, err)
			assert.Equal(t, []volumes.Volume{expected}, found)
			return false, nil
		})
		require.NoError(t, err)
		assert.Equal(t, 1, callbacks)
	}
	assert.Equal(t, []volumes.Volume{alphaFirst, alphaLater, bravo, zulu}, list(opts))
	descending := opts
	descending.Sort = "name:desc"
	assert.Equal(t, []volumes.Volume{zulu, bravo, alphaLater, alphaFirst}, list(descending))
	defaultOrder := opts
	defaultOrder.Sort = ""
	assert.Equal(t, []volumes.Volume{alphaLater, bravo, alphaFirst, zulu}, list(defaultOrder))
	first(alphaFirst)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+bravo.ID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = volumeattach.Create(t.Context(), compute, fixtureServerID, volumeattach.CreateOpts{
		VolumeID: alphaFirst.ID, Device: "/dev/vdc",
	}).Extract()
	require.NoError(t, err)
	attached, err := volumes.Get(t.Context(), storage, alphaFirst.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "in-use", attached.Status)
	require.Len(t, attached.Attachments, 1)
	assert.Equal(t, fixtureServerID, attached.Attachments[0].ServerID)
	normalized := *attached
	normalized.Status = alphaFirst.Status
	normalized.Attachments, normalized.UpdatedAt = alphaFirst.Attachments, alphaFirst.UpdatedAt
	assert.Equal(t, alphaFirst, normalized)
	first(alphaLater)
	assert.Equal(t, []volumes.Volume{alphaLater, bravo, zulu}, list(opts))
	require.NoError(t, volumeattach.Delete(t.Context(), compute, fixtureServerID, alphaFirst.ID).ExtractErr())
	restored, err := volumes.Get(t.Context(), storage, alphaFirst.ID).Extract()
	require.NoError(t, err)
	want := alphaFirst
	want.UpdatedAt = restored.UpdatedAt
	assert.Equal(t, &want, restored)
	first(*restored)
	assert.Equal(t, []volumes.Volume{*restored, alphaLater, bravo, zulu}, list(opts))
	assert.Equal(t, []volumes.Volume{alphaLater, bravo, *restored, zulu}, list(defaultOrder))
	_, err = volumes.Get(t.Context(), storage, bravo.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range []volumes.Volume{zulu, bravo, alphaLater} {
		current, err := volumes.Get(t.Context(), storage, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
