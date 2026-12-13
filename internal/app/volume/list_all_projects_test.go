package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L633-L690
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L120-L150
func TestAllProjectsListsSpanProjectsAndFilterByProject(t *testing.T) {
	fixture := newOwnershipFixture()
	service, seed := fixture.service, fixture.seed
	owned, err := service.Create(receiverProject, receiverUser, "receiver volume", "", 1)
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(owned.ID))
	snapshot, err := service.CreateSnapshot(receiverProject, owned.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	backup, err := service.CreateBackup(receiverProject, owned.ID, app.BackupCreateOptions{})
	require.NoError(t, err)
	receiver := receiverProject

	own, err := service.ListPage(seed.ProjectID, app.PageOptions{Limit: -1})
	require.NoError(t, err)
	all, err := service.ListPage(seed.ProjectID, app.PageOptions{Limit: -1, AllProjects: true})
	require.NoError(t, err)
	filtered, err := service.ListPage(seed.ProjectID, app.PageOptions{
		Limit: -1, AllProjects: true, Filter: app.ListFilter{ProjectID: &receiver},
	})
	require.NoError(t, err)
	afterForeignMarker, err := service.ListPage(seed.ProjectID, app.PageOptions{
		Limit: -1, AllProjects: true, Marker: &owned.ID,
	})
	require.NoError(t, err)
	snapshots, err := service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{Limit: -1, AllProjects: true})
	require.NoError(t, err)
	backups, err := service.ListBackupsPage(seed.ProjectID, app.BackupPageOptions{Limit: -1, AllProjects: true})
	require.NoError(t, err)
	_, foreignMarker := service.ListBackupsPage(seed.ProjectID, app.BackupPageOptions{Limit: -1, Marker: &backup.ID})

	assert.Len(t, own.Volumes, 1)
	assert.Len(t, all.Volumes, 2)
	require.Len(t, filtered.Volumes, 1)
	assert.Equal(t, owned.ID, filtered.Volumes[0].ID)
	for _, volume := range afterForeignMarker.Volumes {
		assert.NotEqual(t, owned.ID, volume.ID)
	}
	require.Len(t, snapshots.Snapshots, 1)
	assert.Equal(t, snapshot.ID, snapshots.Snapshots[0].ID)
	require.Len(t, backups.Backups, 1)
	assert.Equal(t, backup.ID, backups.Backups[0].ID)
	assert.ErrorIs(t, foreignMarker, app.ErrBackupNotFound)
}
