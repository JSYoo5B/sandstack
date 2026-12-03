package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/backups.py#L37-L61
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/backup/api.py#L644-L652
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/objects/backup.py#L181-L192
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L6730-L6762
func TestUpdateBackupReplacesSuppliedFieldsInAnyStatus(t *testing.T) {
	fixture := newBackupFixture(domain.Volume{ID: fixtureID, ProjectID: "project", Size: 2, State: domain.StateAvailable})
	service, seed := fixture.service, fixture.seed
	created, err := service.CreateBackup(seed.ProjectID, seed.ID, app.BackupCreateOptions{
		Name: text("nightly"), Description: text("full"), Metadata: map[string]string{"tier": "gold", "owner": "ops"},
	})
	require.NoError(t, err)
	fixture.tick()

	_, foreignErr := service.UpdateBackup("foreign", created.ID, app.BackupUpdate{Name: &domain.NullableText{}})
	_, missingErr := service.UpdateBackup(seed.ProjectID, "missing", app.BackupUpdate{})
	unchanged, err := service.UpdateBackup(seed.ProjectID, created.ID, app.BackupUpdate{})
	require.NoError(t, err)

	assert.ErrorIs(t, foreignErr, app.ErrBackupNotFound)
	assert.ErrorIs(t, missingErr, app.ErrBackupNotFound)
	assert.Equal(t, created, unchanged)

	renamed, err := service.UpdateBackup(seed.ProjectID, created.ID, app.BackupUpdate{
		Name:     &domain.NullableText{Value: "weekly", Valid: true},
		Metadata: map[string]string{"tier": "silver"},
	})
	require.NoError(t, err)
	stored := fixture.backup(t, created.ID)

	assert.Equal(t, domain.StateCreating, stored.State)
	assert.Equal(t, domain.NullableText{Value: "weekly", Valid: true}, stored.Name)
	assert.Equal(t, domain.NullableText{Value: "full", Valid: true}, stored.Description)
	assert.Equal(t, map[string]string{"tier": "silver"}, stored.Metadata)
	assert.Equal(t, fixture.now, stored.UpdatedAt)
	assert.Equal(t, stored, renamed)

	fixture.tick()
	cleared, err := service.UpdateBackup(seed.ProjectID, created.ID, app.BackupUpdate{
		Description: &domain.NullableText{}, Metadata: map[string]string{},
	})
	require.NoError(t, err)
	cleared.Metadata["late"] = "write"

	assert.Equal(t, domain.NullableText{}, fixture.backup(t, created.ID).Description)
	assert.Empty(t, fixture.backup(t, created.ID).Metadata)
	assert.Equal(t, fixture.now, fixture.backup(t, created.ID).UpdatedAt)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/backup/api.py#L330-L346
func TestBackupMetadataStaysOnBackupAcrossRestore(t *testing.T) {
	fixture := newBackupFixture(domain.Volume{
		ID: fixtureID, ProjectID: "project", Size: 2, State: domain.StateAvailable,
		Metadata: map[string]string{"team": "storage"},
	})
	service, seed := fixture.service, fixture.seed
	supplied := map[string]string{"tier": "gold"}
	created, err := service.CreateBackup(seed.ProjectID, seed.ID, app.BackupCreateOptions{Metadata: supplied})
	require.NoError(t, err)
	supplied["tier"] = "changed"
	require.NoError(t, service.FinishBackupCreation(created.ID, false))

	restore, err := service.RestoreBackup(seed.ProjectID, "user", created.ID, "", nil)
	require.NoError(t, err)
	require.NoError(t, service.FinishBackupRestore(created.ID, false))
	restored := fixture.volume(t, restore.VolumeID)

	assert.Equal(t, map[string]string{"tier": "gold"}, fixture.backup(t, created.ID).Metadata)
	assert.Equal(t, map[string]string{"team": "storage", "src_backup_id": created.ID}, restored.Metadata)
}
