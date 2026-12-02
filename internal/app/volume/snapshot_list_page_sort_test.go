package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestSnapshotCreationOrderUsesStrictTupleMarkersAndKeepsInternalIDOrder(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "owner", State: domain.StateAvailable, Size: 1}
	ids := []string{
		"90000000-0000-4000-8000-000000000000",
		"10000000-0000-4000-8000-000000000000",
		"30000000-0000-4000-8000-000000000000",
	}
	service := app.New(seed, func() time.Time { return now }, func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	create := func(name string) domain.Snapshot {
		t.Helper()
		created, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{
			Name: name, Metadata: map[string]string{"role": "baseline"},
		})
		require.NoError(t, err)
		require.NoError(t, service.FinishSnapshotCreation(created.ID, false))
		available, err := service.GetSnapshot(seed.ProjectID, created.ID)
		require.NoError(t, err)
		return available
	}
	older := create("excluded")
	now = now.Add(time.Hour)
	low, high := create("selected"), create("selected")
	require.Equal(t, low.CreatedAt, high.CreatedAt)
	want := []domain.Snapshot{high, low, older}
	page, err := service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Sort: app.SortCreatedAtDescending, Limit: -1,
	})
	require.NoError(t, err)
	assert.Equal(t, want, page.Snapshots)
	assert.Equal(t, []domain.Snapshot{low, high, older}, service.ListSnapshots(seed.ProjectID))
	page.Snapshots[0].Metadata["role"] = "caller mutation"
	current, err := service.GetSnapshot(seed.ProjectID, high.ID)
	require.NoError(t, err)
	assert.Equal(t, high, current)
	require.NoError(t, service.SetSnapshotUnavailableDetail(high.ID, true))

	var marker *string
	for _, expected := range want {
		page, err = service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
			Sort: app.SortCreatedAtDescending, Marker: marker, Limit: 1,
		})
		require.NoError(t, err)
		assert.Equal(t, app.SnapshotPage{Snapshots: []domain.Snapshot{expected}, NextMarker: expected.ID}, page)
		id := expected.ID
		marker = &id
	}
	page, err = service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Sort: app.SortCreatedAtDescending, Marker: marker, Limit: 1,
	})
	require.NoError(t, err)
	assert.Empty(t, page.Snapshots)
	assert.Empty(t, page.NextMarker)
	excluded := "excluded"
	page, err = service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Filter: app.SnapshotFilter{Name: &excluded}, Sort: app.SortCreatedAtDescending,
		Marker: &high.ID, Limit: -1,
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.Snapshot{older}, page.Snapshots)
	_, err = service.ListSnapshotsPage("foreign", app.SnapshotPageOptions{
		Sort: app.SortCreatedAtDescending, Marker: &high.ID, Limit: 0,
	})
	assert.ErrorIs(t, err, app.ErrSnapshotNotFound)
	missing := "missing"
	_, err = service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Sort: app.SortCreatedAtDescending, Marker: &missing, Limit: 0,
	})
	assert.ErrorIs(t, err, app.ErrSnapshotNotFound)
	_, err = service.GetSnapshotDetail(seed.ProjectID, high.ID)
	assert.ErrorIs(t, err, app.ErrSnapshotDetailUnavailable)
	current, err = service.GetSnapshotDetail(seed.ProjectID, high.ID)
	require.NoError(t, err)
	assert.Equal(t, high, current)
}
