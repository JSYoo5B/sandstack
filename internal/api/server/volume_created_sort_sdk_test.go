package server_test

import (
	"context"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudSelectsNewestAvailableVolumeAcrossAttachmentChanges(t *testing.T) {
	f := createBootableFilterFixtures(t)
	baseline := []volumes.Volume{f.a, f.b, f.off}
	sort.Slice(baseline, func(i, j int) bool {
		if baseline[i].CreatedAt.Equal(baseline[j].CreatedAt) {
			return baseline[i].ID > baseline[j].ID
		}
		return baseline[i].CreatedAt.After(baseline[j].CreatedAt)
	})
	opts := volumes.ListOpts{Name: "boot choice", Status: "available", Limit: 1, Sort: "created_at:desc"}
	list := func(client *gophercloud.ServiceClient, options volumes.ListOpts) []volumes.Volume {
		t.Helper()
		pages, err := volumes.List(client, options).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := volumes.ExtractVolumes(pages)
		require.NoError(t, err)
		return listed
	}
	first := func(want volumes.Volume) {
		t.Helper()
		callbacks := 0
		err := volumes.List(f.client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
			callbacks++
			listed, err := volumes.ExtractVolumes(page)
			require.NoError(t, err)
			assert.Equal(t, []volumes.Volume{want}, listed)
			return false, nil
		})
		require.NoError(t, err)
		assert.Equal(t, 1, callbacks)
	}
	first(baseline[0])
	assert.Equal(t, baseline, list(f.client, opts))
	assert.Equal(t, []volumes.Volume{f.foreign}, list(f.secondary, opts))
	marked := opts
	marked.Marker, marked.Offset = baseline[0].ID, 1
	assert.Equal(t, []volumes.Volume{baseline[2]}, list(f.client, marked))

	ascending := append([]volumes.Volume(nil), baseline...)
	sort.Slice(ascending, func(i, j int) bool { return ascending[i].ID < ascending[j].ID })
	byID := opts
	byID.Sort = "id:asc"
	assert.Equal(t, ascending, list(f.client, byID))
	byID.Sort = ""
	assert.Equal(t, ascending, list(f.client, byID))

	provider := authenticate(t, f.instance)
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	newest := baseline[0]
	attachment, err := volumeattach.Create(t.Context(), compute, fixtureServerID, volumeattach.CreateOpts{
		VolumeID: newest.ID, Device: "/dev/vdc",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, newest.ID, attachment.VolumeID)
	attached, err := volumes.Get(t.Context(), f.client, newest.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "in-use", attached.Status)
	require.Len(t, attached.Attachments, 1)
	assert.Equal(t, fixtureServerID, attached.Attachments[0].ServerID)
	normalized := *attached
	normalized.Status, normalized.Attachments, normalized.UpdatedAt = newest.Status, newest.Attachments, newest.UpdatedAt
	assert.Equal(t, newest, normalized)
	first(baseline[1])
	assert.Equal(t, baseline[1:], list(f.client, opts))

	require.NoError(t, volumeattach.Delete(t.Context(), compute, fixtureServerID, newest.ID).ExtractErr())
	restored, err := volumes.Get(t.Context(), f.client, newest.ID).Extract()
	require.NoError(t, err)
	want := newest
	want.UpdatedAt = restored.UpdatedAt
	assert.Equal(t, &want, restored)
	baseline[0] = *restored
	first(*restored)
	assert.Equal(t, baseline, list(f.client, opts))
	for _, expected := range []volumes.Volume{baseline[1], baseline[2], f.other, f.pending} {
		current, err := volumes.Get(t.Context(), f.client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
