package server_test

import (
	"context"
	"maps"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L141-L187
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L6392-L6417
func TestGophercloudSelectsOldestBackupThenRestoresItsSourceMetadata(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewBlockStorageV3(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(path string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	source := createBackupControlVolume(t, instance, client, "oldest backup source",
		map[string]string{"source": "saved", "literal": "%2F+"})
	var creationOrder []backups.Backup
	for range 3 {
		created, err := backups.Create(t.Context(), client, backups.CreateOpts{
			VolumeID: source.ID, Name: "oldest backup choice", Description: "preserved full backup",
		}).Extract()
		require.NoError(t, err)
		control(backupControlPath(created.ID, "complete-create"))
		current, err := backups.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		require.Equal(t, "available", current.Status)
		require.False(t, current.IsIncremental)
		if len(creationOrder) > 0 {
			require.True(t, creationOrder[len(creationOrder)-1].CreatedAt.Before(current.CreatedAt))
		}
		creationOrder = append(creationOrder, *current)
	}
	list := func(t *testing.T, detailed bool) []backups.Backup {
		t.Helper()
		pager := backups.List(client, backups.ListOpts{Sort: "created_at:asc", Limit: 1})
		if detailed {
			pager = backups.ListDetail(client, backups.ListDetailOpts{Sort: "created_at:asc", Limit: 1})
		}
		pages, err := pager.AllPages(t.Context())
		require.NoError(t, err)
		found, err := backups.ExtractBackups(pages)
		require.NoError(t, err)
		return found
	}
	summary := make([]backups.Backup, len(creationOrder))
	for i, record := range creationOrder {
		summary[i] = backups.Backup{ID: record.ID, Name: record.Name}
	}
	t.Run("summary", func(t *testing.T) { assert.Equal(t, summary, list(t, false)) })
	t.Run("detail", func(t *testing.T) { assert.Equal(t, creationOrder, list(t, true)) })
	if t.Failed() {
		return
	}
	sourceBaseline, err := volumes.Get(t.Context(), client, source.ID).Extract()
	require.NoError(t, err)
	target := createBackupControlVolume(t, instance, client, "oldest backup restore target",
		map[string]string{"target": "old"})
	control("/_sandstack/volume/volumes/" + source.ID + "/unavailable-detail")
	var selected backups.Backup
	callbacks := 0
	err = backups.ListDetail(client, backups.ListDetailOpts{Sort: "created_at:asc", Limit: 1}).EachPage(
		t.Context(), func(_ context.Context, page pagination.Page) (bool, error) {
			callbacks++
			found, err := backups.ExtractBackups(page)
			require.NoError(t, err)
			require.Len(t, found, 1)
			selected = found[0]
			assert.Equal(t, creationOrder[0], selected)
			return false, nil
		})
	require.NoError(t, err)
	assert.Equal(t, 1, callbacks)
	require.NotEmpty(t, selected.ID)
	require.Equal(t, "available", selected.Status)
	assert.Equal(t, summary, list(t, false))
	restored, err := backups.RestoreFromBackup(t.Context(), client, selected.ID, backups.RestoreOpts{VolumeID: target.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, selected.ID, restored.BackupID)
	assert.Equal(t, target.ID, restored.VolumeID)
	assert.Equal(t, target.Name, restored.VolumeName)
	pendingBackup, err := backups.Get(t.Context(), client, selected.ID).Extract()
	require.NoError(t, err)
	wantBackup := selected
	wantBackup.Status, wantBackup.UpdatedAt = "restoring", pendingBackup.UpdatedAt
	assert.Equal(t, &wantBackup, pendingBackup)
	pendingTarget, err := volumes.Get(t.Context(), client, target.ID).Extract()
	require.NoError(t, err)
	wantTarget := *target
	wantTarget.Status, wantTarget.UpdatedAt = "restoring-backup", pendingTarget.UpdatedAt
	assert.Equal(t, &wantTarget, pendingTarget)
	control(backupControlPath(selected.ID, "complete-restore"))
	finishedBackup, err := backups.Get(t.Context(), client, selected.ID).Extract()
	require.NoError(t, err)
	wantBackup.Status, wantBackup.UpdatedAt = "available", finishedBackup.UpdatedAt
	assert.Equal(t, &wantBackup, finishedBackup)
	finishedTarget, err := volumes.Get(t.Context(), client, target.ID).Extract()
	require.NoError(t, err)
	wantTarget.Status, wantTarget.UpdatedAt = "available", finishedTarget.UpdatedAt
	wantTarget.Metadata = maps.Clone(sourceBaseline.Metadata)
	wantTarget.Metadata["src_backup_id"] = selected.ID
	assert.Equal(t, &wantTarget, finishedTarget)
	assert.Equal(t, selected.Size, finishedTarget.Size)
	creationOrder[0] = *finishedBackup
	assert.Equal(t, summary, list(t, false))
	assert.Equal(t, creationOrder, list(t, true))
	_, err = volumes.Get(t.Context(), client, source.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	sourceAfter, err := volumes.Get(t.Context(), client, source.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, sourceBaseline, sourceAfter)
	for _, expected := range creationOrder {
		current, err := backups.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
