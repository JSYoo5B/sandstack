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

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L4060-L4075
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
func TestGophercloudSelectsOldestSnapshotThenRestoresItsImageProvenance(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	complete := func(path string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	source, err := volumes.Create(t.Context(), client, volumes.CreateOpts{
		Name: "oldest snapshot source", Size: 2, ImageID: fixtureImageID,
		Metadata: map[string]string{"source": "preserved source metadata"},
	}, nil).Extract()
	require.NoError(t, err)
	complete(volumeCompleteCreatePath(source.ID))
	var creationOrder []snapshots.Snapshot
	for range 3 {
		created, err := snapshots.Create(t.Context(), client, snapshots.CreateOpts{
			VolumeID: source.ID, Name: "oldest snapshot choice", Description: "preserved snapshot metadata",
			Metadata: map[string]string{"snapshot": "preserved annotation"},
		}).Extract()
		require.NoError(t, err)
		complete(snapshotControlPath(created.ID, "complete-create"))
		current, err := snapshots.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		if len(creationOrder) > 0 {
			require.True(t, creationOrder[len(creationOrder)-1].CreatedAt.Before(current.CreatedAt))
		}
		creationOrder = append(creationOrder, *current)
	}
	opts := snapshots.ListOpts{Name: "oldest snapshot choice", Status: "available", Sort: "created_at:asc", Limit: 1}
	list := func(t *testing.T, detailed bool) []snapshots.Snapshot {
		t.Helper()
		pager := snapshots.List(client, opts)
		if detailed {
			pager = snapshots.ListDetail(client, opts)
		}
		pages, err := pager.AllPages(t.Context())
		require.NoError(t, err)
		found, err := snapshots.ExtractSnapshots(pages)
		require.NoError(t, err)
		return found
	}
	summary := append([]snapshots.Snapshot(nil), creationOrder...)
	for i := range summary {
		summary[i].ProjectID, summary[i].Progress = "", ""
	}
	t.Run("summary", func(t *testing.T) { assert.Equal(t, summary, list(t, false)) })
	t.Run("detail", func(t *testing.T) { assert.Equal(t, creationOrder, list(t, true)) })
	if t.Failed() {
		return
	}
	sourceBaseline, err := volumes.Get(t.Context(), client, source.ID).Extract()
	require.NoError(t, err)
	require.Equal(t, "true", sourceBaseline.Bootable)
	require.Equal(t, fixtureImageID, sourceBaseline.VolumeImageMetadata["image_id"])
	complete(snapshotControlPath(creationOrder[0].ID, "unavailable-detail"))
	var selected snapshots.Snapshot
	callbacks := 0
	err = snapshots.ListDetail(client, opts).EachPage(t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
		callbacks++
		found, err := snapshots.ExtractSnapshots(page)
		require.NoError(t, err)
		require.Len(t, found, 1)
		selected = found[0]
		assert.Equal(t, creationOrder[0], selected)
		return false, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.NotEmpty(t, selected.ID)
	restoreMetadata := map[string]string{"restore": "requested metadata"}
	createdVolume, err := volumes.Create(t.Context(), client, volumes.CreateOpts{
		SnapshotID: selected.ID, Name: "restored oldest snapshot", Metadata: restoreMetadata,
	}, nil).Extract()
	require.NoError(t, err)
	assert.Equal(t, "creating", createdVolume.Status)
	assert.Equal(t, selected.ID, createdVolume.SnapshotID)
	assert.Equal(t, selected.Size, createdVolume.Size)
	assert.Equal(t, restoreMetadata, createdVolume.Metadata)
	assert.Equal(t, "false", createdVolume.Bootable)
	assert.Nil(t, createdVolume.VolumeImageMetadata)
	complete(volumeCompleteCreatePath(createdVolume.ID))
	available, err := volumes.Get(t.Context(), client, createdVolume.ID).Extract()
	require.NoError(t, err)
	want := *createdVolume
	want.Status, want.Bootable = "available", "true"
	want.VolumeImageMetadata, want.UpdatedAt = sourceBaseline.VolumeImageMetadata, available.UpdatedAt
	want.TenantID = volumeProjectID(t, provider)
	assert.Equal(t, &want, available)
	assert.Equal(t, summary, list(t, false))
	assert.Equal(t, creationOrder, list(t, true))
	_, err = snapshots.Get(t.Context(), client, selected.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range creationOrder {
		current, err := snapshots.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
	sourceAfter, err := volumes.Get(t.Context(), client, source.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, sourceBaseline, sourceAfter)
}
