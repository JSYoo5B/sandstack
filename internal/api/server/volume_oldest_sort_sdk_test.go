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

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L141-L187
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
func TestGophercloudSelectsOldestAvailableVolumeAcrossAttachmentChanges(t *testing.T) {
	f := createBootableFilterFixtures(t)
	require.True(t, f.a.CreatedAt.Before(f.b.CreatedAt))
	require.True(t, f.b.CreatedAt.Before(f.off.CreatedAt))
	opts := volumes.ListOpts{Name: "boot choice", Status: "available", Sort: "created_at:asc", Limit: 1}
	list := func(options volumes.ListOpts) []volumes.Volume {
		t.Helper()
		pages, err := volumes.List(f.client, options).AllPages(t.Context())
		require.NoError(t, err)
		found, err := volumes.ExtractVolumes(pages)
		require.NoError(t, err)
		return found
	}
	assert.Equal(t, []volumes.Volume{f.a, f.b, f.off}, list(opts))
	first := func(expected volumes.Volume) volumes.Volume {
		t.Helper()
		var selected volumes.Volume
		callbacks := 0
		err := volumes.List(f.client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
			callbacks++
			found, err := volumes.ExtractVolumes(page)
			require.NoError(t, err)
			require.Len(t, found, 1)
			selected = found[0]
			assert.Equal(t, expected, selected)
			return false, nil
		})
		require.NoError(t, err)
		assert.Equal(t, 1, callbacks)
		require.NotEmpty(t, selected.ID)
		return selected
	}
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+f.a.ID+"/unavailable-detail", "", f.admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	selected := first(f.a)
	provider := authenticate(t, f.instance)
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	attachment, err := volumeattach.Create(t.Context(), compute, fixtureServerID, volumeattach.CreateOpts{
		VolumeID: selected.ID, Device: "/dev/vdc",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, attachment.VolumeID)
	inUse := opts
	inUse.Status = "in-use"
	attached := list(inUse)
	require.Len(t, attached, 1)
	assert.Equal(t, "in-use", attached[0].Status)
	require.Len(t, attached[0].Attachments, 1)
	assert.Equal(t, fixtureServerID, attached[0].Attachments[0].ServerID)
	normalized := attached[0]
	normalized.Status = selected.Status
	normalized.Attachments, normalized.UpdatedAt = selected.Attachments, selected.UpdatedAt
	assert.Equal(t, selected, normalized)
	assert.Equal(t, []volumes.Volume{f.b, f.off}, list(opts))
	first(f.b)
	require.NoError(t, volumeattach.Delete(t.Context(), compute, fixtureServerID, selected.ID).ExtractErr())
	restored := list(opts)
	require.Len(t, restored, 3)
	want := selected
	want.UpdatedAt = restored[0].UpdatedAt
	assert.Equal(t, []volumes.Volume{want, f.b, f.off}, restored)
	first(want)
	assert.Empty(t, list(inUse))
	// Live list views observed both transitions without consuming detail failure.
	_, err = volumes.Get(t.Context(), f.client, selected.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := volumes.Get(t.Context(), f.client, selected.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &want, recovered)
	for _, expected := range []volumes.Volume{f.b, f.off, f.other, f.pending} {
		current, err := volumes.Get(t.Context(), f.client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
