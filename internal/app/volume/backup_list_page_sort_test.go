package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestBackupCreationOrderUsesTupleMarkersWithoutChangingInternalIDOrder(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "owner", State: domain.StateAvailable, Size: 1,
		Metadata: map[string]string{"role": "baseline"},
	}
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
		created, err := service.CreateBackup(seed.ProjectID, seed.ID, app.BackupCreateOptions{Name: &name})
		require.NoError(t, err)
		require.NoError(t, service.FinishBackupCreation(created.ID, false))
		available, err := service.GetBackup(seed.ProjectID, created.ID)
		require.NoError(t, err)
		return available
	}
	older := create("excluded")
	now = now.Add(time.Hour)
	low, high := create("selected"), create("selected")
	require.Equal(t, low.CreatedAt, high.CreatedAt)
	want := []domain.Backup{high, low, older}
	page, err := service.ListBackupsPage(seed.ProjectID, app.BackupPageOptions{
		Sort: app.SortCreatedAtDescending, Limit: -1,
	})
	require.NoError(t, err)
	assert.Equal(t, want, page.Backups)
	internal, err := service.ListBackupsPage(seed.ProjectID, app.BackupPageOptions{Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Backup{low, high, older}, internal.Backups)
	page.Backups[0].Source.Metadata["role"] = "caller mutation"
	current, err := service.GetBackup(seed.ProjectID, high.ID)
	require.NoError(t, err)
	assert.Equal(t, high, current)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))

	var marker *string
	for _, expected := range want {
		page, err = service.ListBackupsPage(seed.ProjectID, app.BackupPageOptions{
			Sort: app.SortCreatedAtDescending, Marker: marker, Limit: 1,
		})
		require.NoError(t, err)
		assert.Equal(t, app.BackupPage{Backups: []domain.Backup{expected}, NextMarker: expected.ID}, page)
		id := expected.ID
		marker = &id
	}
	page, err = service.ListBackupsPage(seed.ProjectID, app.BackupPageOptions{
		Sort: app.SortCreatedAtDescending, Marker: marker, Limit: 1,
	})
	require.NoError(t, err)
	assert.Empty(t, page.Backups)
	assert.Empty(t, page.NextMarker)
	excluded := "excluded"
	page, err = service.ListBackupsPage(seed.ProjectID, app.BackupPageOptions{
		Filter: app.BackupFilter{Name: &excluded}, Sort: app.SortCreatedAtDescending,
		Marker: &high.ID, Limit: -1,
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.Backup{older}, page.Backups)
	foreign, err := service.ListBackupsPage("foreign", app.BackupPageOptions{
		Sort: app.SortCreatedAtDescending, Limit: -1,
	})
	require.NoError(t, err)
	assert.Empty(t, foreign.Backups)
	_, err = service.ListBackupsPage("foreign", app.BackupPageOptions{
		Sort: app.SortCreatedAtDescending, Marker: &high.ID, Limit: 0,
	})
	assert.ErrorIs(t, err, app.ErrBackupNotFound)
	missing := "missing"
	_, err = service.ListBackupsPage(seed.ProjectID, app.BackupPageOptions{
		Sort: app.SortCreatedAtDescending, Marker: &missing, Limit: 0,
	})
	assert.ErrorIs(t, err, app.ErrBackupNotFound)
	_, err = service.Get(seed.ProjectID, seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
	current, err = service.GetBackup(seed.ProjectID, high.ID)
	require.NoError(t, err)
	assert.Equal(t, high, current)
}
