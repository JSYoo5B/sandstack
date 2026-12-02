package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestOldestBackupPagesUseStrictAscendingTuplesAndPreserveRestoreFault(t *testing.T) {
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
	create := func(name string) domain.Backup {
		t.Helper()
		created, err := service.CreateBackup("owner", seed.ID, app.BackupCreateOptions{Name: &name})
		require.NoError(t, err)
		require.NoError(t, service.FinishBackupCreation(created.ID, false))
		available, err := service.GetBackup("owner", created.ID)
		require.NoError(t, err)
		return available
	}
	older := create("excluded")
	now = now.Add(time.Hour)
	low, high := create("selected"), create("selected")
	want := []domain.Backup{older, low, high}
	var marker *string
	for _, expected := range want {
		page, err := service.ListBackupsPage("owner", app.BackupPageOptions{
			Sort: app.SortCreatedAtAscending, Marker: marker, Limit: 1,
		})
		require.NoError(t, err)
		assert.Equal(t, app.BackupPage{Backups: []domain.Backup{expected}, NextMarker: expected.ID}, page)
		id := expected.ID
		marker = &id
	}
	page, err := service.ListBackupsPage("owner", app.BackupPageOptions{
		Sort: app.SortCreatedAtAscending, Marker: marker, Limit: 1,
	})
	require.NoError(t, err)
	assert.Empty(t, page.Backups)
	selected := "selected"
	page, err = service.ListBackupsPage("owner", app.BackupPageOptions{
		Filter: app.BackupFilter{Name: &selected}, Sort: app.SortCreatedAtAscending, Marker: &older.ID, Limit: -1,
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.Backup{low, high}, page.Backups)
	internal, err := service.ListBackupsPage("owner", app.BackupPageOptions{Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Backup{low, high, older}, internal.Backups)
	newest, err := service.ListBackupsPage("owner", app.BackupPageOptions{Sort: app.SortCreatedAtDescending, Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Backup{high, low, older}, newest.Backups)
	_, err = service.ListBackupsPage("foreign", app.BackupPageOptions{
		Sort: app.SortCreatedAtAscending, Marker: &older.ID, Limit: 0,
	})
	assert.ErrorIs(t, err, app.ErrBackupNotFound)
	missing := "missing"
	_, err = service.ListBackupsPage("owner", app.BackupPageOptions{
		Sort: app.SortCreatedAtAscending, Marker: &missing, Limit: 0,
	})
	assert.ErrorIs(t, err, app.ErrBackupNotFound)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	page, err = service.ListBackupsPage("owner", app.BackupPageOptions{Sort: app.SortCreatedAtAscending, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Backup{older}, page.Backups)
	restored, err := service.RestoreBackup("owner", "user", older.ID, seed.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, older.ID, restored.BackupID)
	require.NoError(t, service.FinishBackupRestore(older.ID, false))
	_, err = service.Get("owner", seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
	current, err := service.Get("owner", seed.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StateAvailable, current.State)
}

func TestOldestBackupListingDoesNotUseDataTimestampOrChangeIncrementalParent(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "owner", State: domain.StateAvailable, Size: 1}
	next := 0
	service := app.New(seed, func() time.Time { return now }, func() string {
		next++
		return []string{
			"10000000-0000-4000-8000-000000000001",
			"10000000-0000-4000-8000-000000000002",
			"10000000-0000-4000-8000-000000000003",
			"10000000-0000-4000-8000-000000000004",
			"10000000-0000-4000-8000-000000000005",
		}[next-1]
	})
	snapshot, err := service.CreateSnapshot("owner", seed.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
	create := func(options app.BackupCreateOptions) domain.Backup {
		t.Helper()
		created, err := service.CreateBackup("owner", seed.ID, options)
		require.NoError(t, err)
		require.NoError(t, service.FinishBackupCreation(created.ID, false))
		backup, err := service.GetBackup("owner", created.ID)
		require.NoError(t, err)
		return backup
	}
	now = now.Add(time.Hour)
	oldest := create(app.BackupCreateOptions{})
	now = now.Add(time.Hour)
	latestData := create(app.BackupCreateOptions{})
	now = now.Add(time.Hour)
	snapshotCopy := create(app.BackupCreateOptions{SnapshotID: snapshot.ID})
	require.True(t, snapshotCopy.DataTimestamp.Before(oldest.DataTimestamp))
	page, err := service.ListBackupsPage("owner", app.BackupPageOptions{Sort: app.SortCreatedAtAscending, Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Backup{oldest, latestData, snapshotCopy}, page.Backups)
	now = now.Add(time.Hour)
	incremental, err := service.CreateBackup("owner", seed.ID, app.BackupCreateOptions{Incremental: true})
	require.NoError(t, err)
	assert.Equal(t, latestData.ID, incremental.ParentID)
}
