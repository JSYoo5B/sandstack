package volume_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3917-L3931
func TestSnapshotVolumeFilterUsesLiteralSourceAndPreservesRestoreFaults(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "owner", State: domain.StateAvailable, Size: 2}
	next := 0
	service := app.New(seed, func() time.Time { return now }, func() string {
		next++
		return fmt.Sprintf("10000000-0000-4000-8000-%012d", next)
	})
	other, err := service.Create("owner", "user", "other", "", 2)
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(other.ID))
	foreignVolume, err := service.Create("foreign", "user", "private", "", 2)
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(foreignVolume.ID))
	create := func(projectID, volumeID, name string) domain.Snapshot {
		t.Helper()
		now = now.Add(time.Hour)
		snapshot, err := service.CreateSnapshot(projectID, volumeID, app.SnapshotCreateOptions{Name: name})
		require.NoError(t, err)
		require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
		available, err := service.GetSnapshot(projectID, snapshot.ID)
		require.NoError(t, err)
		return available
	}
	first := create("owner", seed.ID, "selected")
	excluded := create("owner", other.ID, "selected")
	last := create("owner", seed.ID, "selected")
	foreign := create("foreign", foreignVolume.ID, "selected")
	available := domain.StateAvailable
	name := "selected"
	filter := app.SnapshotFilter{VolumeID: &seed.ID, Name: &name, Status: &available}
	options := app.SnapshotPageOptions{Filter: filter, Sort: app.SortCreatedAtAscending, Limit: 1}
	page, err := service.ListSnapshotsPage("owner", options)
	require.NoError(t, err)
	assert.Equal(t, []domain.Snapshot{first}, page.Snapshots)
	options.Marker = &first.ID
	page, err = service.ListSnapshotsPage("owner", options)
	require.NoError(t, err)
	assert.Equal(t, []domain.Snapshot{last}, page.Snapshots)
	options.Marker = &excluded.ID
	page, err = service.ListSnapshotsPage("owner", options)
	require.NoError(t, err)
	assert.Equal(t, []domain.Snapshot{last}, page.Snapshots)
	for _, literal := range []string{"", "missing", foreignVolume.ID, "/volumes/" + seed.ID, "eq:" + seed.ID, " " + seed.ID} {
		options.Filter.VolumeID = &literal
		options.Marker = nil
		page, err = service.ListSnapshotsPage("owner", options)
		require.NoError(t, err)
		assert.Empty(t, page.Snapshots, literal)
	}
	options.Filter = filter
	options.Marker = &foreign.ID
	_, err = service.ListSnapshotsPage("owner", options)
	assert.ErrorIs(t, err, app.ErrSnapshotNotFound)
	options.Marker = nil
	options.Filter.Name = nil
	creating := domain.StateCreating
	options.Filter.Status = &creating
	page, err = service.ListSnapshotsPage("owner", options)
	require.NoError(t, err)
	assert.Empty(t, page.Snapshots)
	options.Filter = filter
	require.NoError(t, service.SetSnapshotUnavailableDetail(first.ID, true))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	page, err = service.ListSnapshotsPage("owner", options)
	require.NoError(t, err)
	assert.Equal(t, []domain.Snapshot{first}, page.Snapshots)
	derived, err := service.CreateFromSnapshot("owner", "user", first.ID, "restored", "", 0)
	require.NoError(t, err)
	assert.Equal(t, first.ID, derived.SnapshotID)
	assert.Equal(t, first.Size, derived.Size)
	_, err = service.GetSnapshotDetail("owner", first.ID)
	assert.ErrorIs(t, err, app.ErrSnapshotDetailUnavailable)
	_, err = service.Get("owner", seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
}
