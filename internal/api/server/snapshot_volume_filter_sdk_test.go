package server_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L79-L106
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3917-L3931
func TestGophercloudFiltersSnapshotsBySourceVolumeThenRestoresSelected(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewBlockStorageV3(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(path string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	a, err := volumes.Create(t.Context(), client, volumes.CreateOpts{
		Name: "snapshot source A", Size: 2, ImageID: fixtureImageID,
		Metadata: map[string]string{"source": "A"},
	}, nil).Extract()
	require.NoError(t, err)
	control(volumeCompleteCreatePath(a.ID))
	b := createBackupControlVolume(t, instance, client, "snapshot source B", map[string]string{"source": "B"})
	createSnapshot := func(volumeID string) snapshots.Snapshot {
		t.Helper()
		created, err := snapshots.Create(t.Context(), client, snapshots.CreateOpts{
			VolumeID: volumeID, Name: "volume-filter choice", Description: "preserved snapshot fields",
			Metadata: map[string]string{"snapshot": "saved"},
		}).Extract()
		require.NoError(t, err)
		control(snapshotControlPath(created.ID, "complete-create"))
		current, err := snapshots.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	aFirst, bOnly, aLater := createSnapshot(a.ID), createSnapshot(b.ID), createSnapshot(a.ID)
	require.True(t, aFirst.CreatedAt.Before(bOnly.CreatedAt))
	require.True(t, bOnly.CreatedAt.Before(aLater.CreatedAt))
	opts := snapshots.ListOpts{
		VolumeID: a.ID, Name: "volume-filter choice", Status: "available", Sort: "created_at:asc", Limit: 1,
	}
	list := func(t *testing.T, detailed bool, volumeID string) []snapshots.Snapshot {
		t.Helper()
		options := opts
		options.VolumeID = volumeID
		pager := snapshots.List(client, options)
		if detailed {
			pager = snapshots.ListDetail(client, options)
		}
		pages, err := pager.AllPages(t.Context())
		require.NoError(t, err)
		found, err := snapshots.ExtractSnapshots(pages)
		require.NoError(t, err)
		return found
	}
	projection := func(records []snapshots.Snapshot, detailed bool) []snapshots.Snapshot {
		result := append([]snapshots.Snapshot(nil), records...)
		if !detailed {
			for i := range result {
				result[i].ProjectID, result[i].Progress = "", ""
			}
		}
		return result
	}
	for _, view := range []struct {
		name     string
		detailed bool
	}{{"summary", false}, {"detail", true}} {
		t.Run(view.name, func(t *testing.T) {
			assert.Equal(t, projection([]snapshots.Snapshot{aFirst, aLater}, view.detailed), list(t, view.detailed, a.ID))
			assert.Equal(t, projection([]snapshots.Snapshot{bOnly}, view.detailed), list(t, view.detailed, b.ID))
			assert.Equal(t, projection([]snapshots.Snapshot{aFirst, bOnly, aLater}, view.detailed), list(t, view.detailed, ""))
			assert.Empty(t, list(t, view.detailed, missingVolumeMarker))
		})
	}
	if t.Failed() {
		return
	}
	source, err := volumes.Get(t.Context(), client, a.ID).Extract()
	require.NoError(t, err)
	require.Equal(t, "true", source.Bootable)
	otherBaseline, err := volumes.Get(t.Context(), client, b.ID).Extract()
	require.NoError(t, err)
	control("/_sandstack/volume/volumes/" + source.ID + "/unavailable-detail")
	control(snapshotControlPath(aFirst.ID, "unavailable-detail"))
	var selected snapshots.Snapshot
	callbacks := 0
	err = snapshots.ListDetail(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := snapshots.ExtractSnapshots(page)
		require.NoError(t, err)
		require.Len(t, found, 1)
		selected = found[0]
		assert.Equal(t, aFirst, selected)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.NotEmpty(t, selected.ID)
	restoreMetadata := map[string]string{"restored": "requested metadata"}
	createdVolume, err := volumes.Create(t.Context(), client, volumes.CreateOpts{
		SnapshotID: selected.ID, Name: "volume-filter restoration", Metadata: restoreMetadata,
	}, nil).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, createdVolume.SnapshotID)
	assert.Equal(t, selected.Size, createdVolume.Size)
	assert.Equal(t, restoreMetadata, createdVolume.Metadata)
	control(volumeCompleteCreatePath(createdVolume.ID))
	available, err := volumes.Get(t.Context(), client, createdVolume.ID).Extract()
	require.NoError(t, err)
	want := *createdVolume
	want.Status, want.Bootable = "available", "true"
	want.VolumeImageMetadata, want.UpdatedAt = source.VolumeImageMetadata, available.UpdatedAt
	assert.Empty(t, want.TenantID)
	assert.NotEmpty(t, available.TenantID)
	want.TenantID = available.TenantID
	assert.Equal(t, &want, available)
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection([]snapshots.Snapshot{aFirst, aLater}, detailed), list(t, detailed, a.ID))
		assert.Equal(t, projection([]snapshots.Snapshot{bOnly}, detailed), list(t, detailed, b.ID))
	}
	_, err = snapshots.Get(t.Context(), client, selected.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recoveredSnapshot, err := snapshots.Get(t.Context(), client, selected.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &selected, recoveredSnapshot)
	_, err = volumes.Get(t.Context(), client, source.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recoveredSource, err := volumes.Get(t.Context(), client, source.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, source, recoveredSource)
	otherSource, err := volumes.Get(t.Context(), client, b.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, otherBaseline, otherSource)
	for _, expected := range []snapshots.Snapshot{bOnly, aLater} {
		current, err := snapshots.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
