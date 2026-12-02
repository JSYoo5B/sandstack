package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestOldestSnapshotPagesPreserveTupleMarkersAndInternalCloneFaults(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "owner", State: domain.StateAvailable, Size: 2}
	ids := []string{
		"90000000-0000-4000-8000-000000000000",
		"10000000-0000-4000-8000-000000000000",
		"30000000-0000-4000-8000-000000000000",
		"50000000-0000-4000-8000-000000000000",
	}
	service := app.New(seed, func() time.Time { return now }, func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	create := func(name string) domain.Snapshot {
		t.Helper()
		created, err := service.CreateSnapshot("owner", seed.ID, app.SnapshotCreateOptions{
			Name: name, Metadata: map[string]string{"role": "baseline"},
		})
		require.NoError(t, err)
		require.NoError(t, service.FinishSnapshotCreation(created.ID, false))
		available, err := service.GetSnapshot("owner", created.ID)
		require.NoError(t, err)
		return available
	}
	older := create("excluded")
	now = now.Add(time.Hour)
	low, high := create("selected"), create("selected")
	want := []domain.Snapshot{older, low, high}
	var marker *string
	for _, expected := range want {
		page, err := service.ListSnapshotsPage("owner", app.SnapshotPageOptions{
			Sort: app.SortCreatedAtAscending, Marker: marker, Limit: 1,
		})
		require.NoError(t, err)
		assert.Equal(t, app.SnapshotPage{Snapshots: []domain.Snapshot{expected}, NextMarker: expected.ID}, page)
		id := expected.ID
		marker = &id
	}
	page, err := service.ListSnapshotsPage("owner", app.SnapshotPageOptions{
		Sort: app.SortCreatedAtAscending, Marker: marker, Limit: 1,
	})
	require.NoError(t, err)
	assert.Empty(t, page.Snapshots)
	selected := "selected"
	page, err = service.ListSnapshotsPage("owner", app.SnapshotPageOptions{
		Filter: app.SnapshotFilter{Name: &selected}, Sort: app.SortCreatedAtAscending, Marker: &older.ID, Limit: -1,
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.Snapshot{low, high}, page.Snapshots)
	require.Len(t, page.Snapshots, 2)
	page.Snapshots[0].Metadata["role"] = "caller mutation"
	current, err := service.GetSnapshot("owner", low.ID)
	require.NoError(t, err)
	assert.Equal(t, low, current)
	assert.Equal(t, []domain.Snapshot{low, high, older}, service.ListSnapshots("owner"))
	newest, err := service.ListSnapshotsPage("owner", app.SnapshotPageOptions{Sort: app.SortCreatedAtDescending, Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Snapshot{high, low, older}, newest.Snapshots)
	_, err = service.ListSnapshotsPage("foreign", app.SnapshotPageOptions{
		Sort: app.SortCreatedAtAscending, Marker: &older.ID, Limit: 0,
	})
	assert.ErrorIs(t, err, app.ErrSnapshotNotFound)
	missing := "missing"
	_, err = service.ListSnapshotsPage("owner", app.SnapshotPageOptions{
		Sort: app.SortCreatedAtAscending, Marker: &missing, Limit: 0,
	})
	assert.ErrorIs(t, err, app.ErrSnapshotNotFound)
	require.NoError(t, service.SetSnapshotUnavailableDetail(older.ID, true))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	page, err = service.ListSnapshotsPage("owner", app.SnapshotPageOptions{Sort: app.SortCreatedAtAscending, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Snapshot{older}, page.Snapshots)
	derived, err := service.CreateFromSnapshot("owner", "user", older.ID, "restored", "", 0)
	require.NoError(t, err)
	assert.Equal(t, older.ID, derived.SnapshotID)
	assert.Equal(t, older.Size, derived.Size)
	_, err = service.GetSnapshotDetail("owner", older.ID)
	assert.ErrorIs(t, err, app.ErrSnapshotDetailUnavailable)
	_, err = service.Get("owner", seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
}
