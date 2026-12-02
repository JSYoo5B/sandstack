package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createBackupControlVolume(
	t *testing.T, instance *httptest.Server, client *gophercloud.ServiceClient, name string, metadata map[string]string,
) *volumes.Volume {
	t.Helper()
	created, err := volumes.Create(t.Context(), client, volumes.CreateOpts{
		Name: name, Description: name + " description", Size: 2, Metadata: metadata,
	}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	read, err := volumes.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	require.Equal(t, "available", read.Status)
	return read
}

// Backup outcomes are SandStack controls. ADRs 0008 and 0009 require
// deterministic effects verified through real SDK resource baselines.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
func TestEscapedBackupCreationControlPreservesOutcomes(t *testing.T) {
	for _, failed := range []bool{false, true} {
		action, opposite, target := "complete-create", "fail-create", "available"
		if failed {
			action, opposite, target = opposite, action, "error"
		}
		t.Run(action, func(t *testing.T) {
			instance := startServer(t, "")
			clients, ctx := newBootClients(t, instance), t.Context()
			source := createBackupControlVolume(t, instance, clients.volume, "backup source", map[string]string{"source": "saved"})
			created, err := backups.Create(ctx, clients.volume, backups.CreateOpts{
				VolumeID: source.ID, Name: "encoded backup", Description: "preserved",
			}).Extract()
			require.NoError(t, err)
			pending, err := backups.Get(ctx, clients.volume, created.ID).Extract()
			require.NoError(t, err)
			require.Equal(t, "creating", pending.Status)
			backingUp, err := volumes.Get(ctx, clients.volume, source.ID).Extract()
			require.NoError(t, err)
			require.Equal(t, "backing-up", backingUp.Status)
			prefix := "/_sandstack/volume/backups/" + strings.Replace(created.ID, "-", "%2D", 1) + "/"
			assertCompletionControlGuards(t, instance, prefix+action, clients.volume.ProviderClient.Token(), func() {
				read, err := backups.Get(ctx, clients.volume, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, pending, read)
				volume, err := volumes.Get(ctx, clients.volume, source.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, backingUp, volume)
			})
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}

			status, _, body := request(t, instance, http.MethodPut, prefix+action, "", admin)

			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			finished, err := backups.Get(ctx, clients.volume, created.ID).Extract()
			require.NoError(t, err)
			want := *pending
			want.Status, want.UpdatedAt = target, finished.UpdatedAt
			if failed {
				want.FailReason = "SandStack injected a backup failure."
			}
			assert.False(t, finished.UpdatedAt.Before(pending.UpdatedAt))
			assert.Equal(t, &want, finished)
			available, err := volumes.Get(ctx, clients.volume, source.ID).Extract()
			require.NoError(t, err)
			wantVolume := *source
			wantVolume.UpdatedAt = available.UpdatedAt
			assert.Equal(t, &wantVolume, available)
			for _, repeat := range []struct {
				action string
				status int
			}{
				{action, http.StatusNoContent}, {opposite, http.StatusConflict},
			} {
				status, _, body := request(t, instance, http.MethodPut, prefix+repeat.action, "", admin)
				require.Equal(t, repeat.status, status, "%s", body)
				read, err := backups.Get(ctx, clients.volume, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, finished, read)
				volume, err := volumes.Get(ctx, clients.volume, source.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, available, volume)
			}
		})
	}
}

func TestEscapedBackupRestoreControlPreservesOutcomes(t *testing.T) {
	for _, failed := range []bool{false, true} {
		action, targetStatus := "complete-restore", "available"
		if failed {
			action, targetStatus = "fail-restore", "error_restoring"
		}
		t.Run(action, func(t *testing.T) {
			instance := startServer(t, "")
			clients, ctx := newBootClients(t, instance), t.Context()
			source := createBackupControlVolume(t, instance, clients.volume, "restore source", map[string]string{"source": "saved"})
			created, err := backups.Create(ctx, clients.volume, backups.CreateOpts{VolumeID: source.ID, Name: "restore backup"}).Extract()
			require.NoError(t, err)
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			status, _, body := request(t, instance, http.MethodPut, backupControlPath(created.ID, "complete-create"), "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			source, err = volumes.Get(ctx, clients.volume, source.ID).Extract()
			require.NoError(t, err)
			target := createBackupControlVolume(t, instance, clients.volume, "preserved target", map[string]string{"target": "old"})
			restored, err := backups.RestoreFromBackup(ctx, clients.volume, created.ID, backups.RestoreOpts{VolumeID: target.ID}).Extract()
			require.NoError(t, err)
			assert.Equal(t, created.ID, restored.BackupID)
			assert.Equal(t, target.ID, restored.VolumeID)
			assert.Equal(t, target.Name, restored.VolumeName)
			pendingBackup, err := backups.Get(ctx, clients.volume, created.ID).Extract()
			require.NoError(t, err)
			require.Equal(t, "restoring", pendingBackup.Status)
			pendingTarget, err := volumes.Get(ctx, clients.volume, target.ID).Extract()
			require.NoError(t, err)
			require.Equal(t, "restoring-backup", pendingTarget.Status)
			prefix := "/_sandstack/volume/backups/" + strings.Replace(created.ID, "-", "%2D", 1) + "/"
			assertCompletionControlGuards(t, instance, prefix+action, clients.volume.ProviderClient.Token(), func() {
				backup, err := backups.Get(ctx, clients.volume, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, pendingBackup, backup)
				volume, err := volumes.Get(ctx, clients.volume, target.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, pendingTarget, volume)
			})

			status, _, body = request(t, instance, http.MethodPut, prefix+action, "", admin)

			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			finishedBackup, err := backups.Get(ctx, clients.volume, created.ID).Extract()
			require.NoError(t, err)
			wantBackup := *pendingBackup
			wantBackup.Status, wantBackup.UpdatedAt = "available", finishedBackup.UpdatedAt
			assert.Equal(t, &wantBackup, finishedBackup)
			finishedTarget, err := volumes.Get(ctx, clients.volume, target.ID).Extract()
			require.NoError(t, err)
			wantTarget := *pendingTarget
			wantTarget.Status, wantTarget.UpdatedAt = targetStatus, finishedTarget.UpdatedAt
			if !failed {
				wantTarget.Metadata = map[string]string{"source": "saved", "src_backup_id": created.ID}
			}
			assert.Equal(t, &wantTarget, finishedTarget)
			for _, repeated := range []string{"complete-restore", "fail-restore"} {
				status, _, body := request(t, instance, http.MethodPut, prefix+repeated, "", admin)
				require.Equal(t, http.StatusConflict, status, "%s", body)
				backup, err := backups.Get(ctx, clients.volume, created.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, finishedBackup, backup)
				volume, err := volumes.Get(ctx, clients.volume, target.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, finishedTarget, volume)
				volume, err = volumes.Get(ctx, clients.volume, source.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, source, volume)
			}
		})
	}
}
