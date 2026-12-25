package volume

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeletingDuringAnOperationDropsWhatTheOperationKept(t *testing.T) {
	seed := staleVolumeFixture()
	created := 0
	service := New(seed, time.Now, func() string {
		created++
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", created)
	})
	snapshot, err := service.CreateSnapshot(seed.ProjectID, seed.ID, SnapshotCreateOptions{RequestID: "req-1"})
	require.NoError(t, err)
	require.NoError(t, service.ForceDeleteSnapshot(seed.ProjectID, snapshot.ID))
	backup, err := service.CreateBackup(seed.ProjectID, seed.ID, BackupCreateOptions{RequestID: "req-2"})
	require.NoError(t, err)
	require.NoError(t, service.ResetBackupStatus(seed.ProjectID, backup.ID, "error"))
	require.NoError(t, service.DeleteBackup(seed.ProjectID, seed.ProjectID, backup.ID))
	require.NoError(t, service.ResetVolumeStatus(seed.ProjectID, seed.ID, VolumeStatusReset{Status: "available"}))
	require.NoError(t, service.StartExtension(seed.ProjectID, seed.ID, 2, "req-3"))
	require.Len(t, service.extensions, 1)
	require.NoError(t, service.ForceDeleteVolume(seed.ProjectID, seed.ID, false))

	assert.Empty(t, service.origins)
	assert.Empty(t, service.extensions)
}

func TestForgettingAServerDropsItsDevicesAndLostAttachments(t *testing.T) {
	seed := staleVolumeFixture()
	service := New(seed, time.Now, func() string { return "00000000-0000-4000-8000-000000000001" })
	service.HoldDevices("server", GuestDevices{Prefix: "/dev/vd", Held: []string{"/dev/vda"}})
	_, err := service.Attach(seed.ProjectID, "server", seed.ID)
	require.NoError(t, err)
	require.NoError(t, service.ResetVolumeStatus(seed.ProjectID, seed.ID, VolumeStatusReset{
		Status: "available", AttachStatus: AttachStatusDetached,
	}))
	require.Len(t, service.OrphanedAttachments("server"), 1)

	service.ForgetServer("server")

	assert.Empty(t, service.OrphanedAttachments("server"))
	assert.Empty(t, service.guestDevices)
}
