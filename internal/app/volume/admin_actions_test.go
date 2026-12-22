package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const adminServerID = "5d4b1a3c-1f0e-4c6a-9d4e-2b7f8a9c0d1e"

func newAdminFixture() *backupFixture {
	return newTransferFixture(domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateAvailable})
}

func legacyAttach(t *testing.T, fixture *backupFixture) domain.Attachment {
	t.Helper()
	attachment, err := fixture.service.LegacyAttach(fixture.seed.ProjectID, fixture.seed.ID, app.AttachRequest{
		InstanceUUID: adminServerID, MountPoint: "/dev/vdb", Mode: app.AttachModeReadWrite,
	})
	require.NoError(t, err)
	return attachment
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L56-L120
func TestResetVolumeStatusRefusesOnlyCinderRejectedStates(t *testing.T) {
	fixture := newAdminFixture()
	service, seed := fixture.service, fixture.seed

	deleting := service.ResetVolumeStatus(seed.ProjectID, seed.ID, app.VolumeStatusReset{Status: "deleting"})
	inUse := service.ResetVolumeStatus(seed.ProjectID, seed.ID, app.VolumeStatusReset{Status: "in-use"})
	foreign := service.ResetVolumeStatus("other", seed.ID, app.VolumeStatusReset{Status: "error"})
	unchanged := fixture.volume(t, seed.ID)
	require.NoError(t, service.ResetVolumeStatus(seed.ProjectID, seed.ID,
		app.VolumeStatusReset{Status: "error_deleting", MigrationStatus: "migrating"}))
	errorDeleting := fixture.volume(t, seed.ID)
	require.NoError(t, service.ResetVolumeStatus(seed.ProjectID, seed.ID, app.VolumeStatusReset{Status: "detaching"}))

	assert.Equal(t, app.ResetStateError{State: "deleting"}, deleting)
	assert.Equal(t, "Cannot reset-state to deleting", deleting.Error())
	assert.ErrorIs(t, inUse, app.ErrResetInUseWithoutAttachments)
	assert.ErrorIs(t, foreign, app.ErrVolumeNotFound)
	assert.Equal(t, domain.StateAvailable, unchanged.State)
	assert.Equal(t, domain.State("error_deleting"), errorDeleting.State)
	assert.Equal(t, domain.StateDetaching, fixture.volume(t, seed.ID).State)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L62-L120
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2234-L2287
func TestResetVolumeAttachStatusDetachedRemovesTheAttachment(t *testing.T) {
	fixture := newAdminFixture()
	service, seed := fixture.service, fixture.seed
	legacyAttach(t, fixture)
	require.NoError(t, service.ResetVolumeStatus(seed.ProjectID, seed.ID, app.VolumeStatusReset{Status: "in-use"}))
	fixture.tick()

	require.NoError(t, service.ResetVolumeStatus(seed.ProjectID, seed.ID,
		app.VolumeStatusReset{Status: "error", AttachStatus: "detached"}))

	volume := fixture.volume(t, seed.ID)
	assert.Equal(t, domain.StateAvailable, volume.State)
	assert.Empty(t, volume.Attachment.ID)
	assert.NotContains(t, volume.AdminMetadata, app.AttachedModeAdminMetadataKey)
	assert.Equal(t, fixture.now, volume.UpdatedAt)
	assert.Empty(t, service.ListAttachments(seed.ProjectID, adminServerID))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L122-L155
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2591-L2663
func TestForceDetachVolume(t *testing.T) {
	t.Run("legacy attachment", func(t *testing.T) {
		fixture := newAdminFixture()
		attachment := legacyAttach(t, fixture)

		err := fixture.service.ForceDetachVolume(fixture.seed.ProjectID, fixture.seed.ID, attachment.ID)

		require.NoError(t, err)
		volume := fixture.volume(t, fixture.seed.ID)
		assert.Equal(t, domain.StateAvailable, volume.State)
		assert.Empty(t, volume.Attachment.ID)
	})
	t.Run("compute attachment", func(t *testing.T) {
		fixture := newAdminFixture()
		_, err := fixture.service.Attach(fixture.seed.ProjectID, adminServerID, fixture.seed.ID, "")
		require.NoError(t, err)

		detachErr := fixture.service.ForceDetachVolume(fixture.seed.ProjectID, fixture.seed.ID, "")

		assert.Equal(t, app.ComputeAttachmentError{ServerID: adminServerID}, detachErr)
		assert.Equal(t, domain.StateInUse, fixture.volume(t, fixture.seed.ID).State)
	})
	t.Run("unknown attachment", func(t *testing.T) {
		fixture := newAdminFixture()

		err := fixture.service.ForceDetachVolume(fixture.seed.ProjectID, fixture.seed.ID, adminServerID)

		assert.Equal(t, app.ComputeAttachmentError{}, err)
		assert.Equal(t, "Detach volume from instance  using the Compute API", err.Error())
	})
	t.Run("maintenance", func(t *testing.T) {
		fixture := newAdminFixture()
		require.NoError(t, fixture.service.ResetVolumeStatus(fixture.seed.ProjectID, fixture.seed.ID,
			app.VolumeStatusReset{Status: "maintenance"}))

		err := fixture.service.ForceDetachVolume(fixture.seed.ProjectID, fixture.seed.ID, "")

		assert.ErrorIs(t, err, app.ErrDetachInMaintenance)
	})
	t.Run("unattached volume", func(t *testing.T) {
		fixture := newAdminFixture()
		require.NoError(t, fixture.service.ResetVolumeStatus(fixture.seed.ProjectID, fixture.seed.ID,
			app.VolumeStatusReset{Status: "error"}))

		require.NoError(t, fixture.service.ForceDetachVolume(fixture.seed.ProjectID, fixture.seed.ID, ""))

		assert.Equal(t, domain.StateAvailable, fixture.volume(t, fixture.seed.ID).State)
	})
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L417-L541
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2108-L2148
func TestForceDeleteVolumeIgnoresStatusButNotAttachmentsOrSnapshots(t *testing.T) {
	fixture := newAdminFixture()
	service, seed := fixture.service, fixture.seed
	snapshot, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
	transfer, err := service.CreateTransfer(seed.ProjectID, seed.ID, nil, false, false)
	require.NoError(t, err)

	withSnapshots := service.ForceDeleteVolume(seed.ProjectID, seed.ID, false)
	require.NoError(t, service.ForceDeleteVolume(seed.ProjectID, seed.ID, true))

	assert.ErrorIs(t, withSnapshots, app.ErrForceDeleteVolumeConflict)
	_, volumeErr := service.Lookup(seed.ProjectID, seed.ID)
	_, snapshotErr := service.GetSnapshot(seed.ProjectID, snapshot.ID)
	_, transferErr := service.GetTransfer(seed.ProjectID, transfer.Transfer.ID)
	assert.ErrorIs(t, volumeErr, app.ErrVolumeNotFound)
	assert.ErrorIs(t, snapshotErr, app.ErrSnapshotNotFound)
	assert.ErrorIs(t, transferErr, app.ErrTransferNotFound)

	attached := newAdminFixture()
	legacyAttach(t, attached)

	attachedErr := attached.service.ForceDeleteVolume(attached.seed.ProjectID, attached.seed.ID, true)

	assert.ErrorIs(t, attachedErr, app.ErrForceDeleteVolumeConflict)
	assert.Equal(t, "Volume  must not be migrating, attached, belong to a group, have snapshots, awaiting a "+
		"transfer, or be disassociated from snapshots after volume transfer.", attachedErr.Error())
	assert.Equal(t, domain.StateInUse, attached.volume(t, attached.seed.ID).State)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L224-L274
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1228-L1259
func TestSnapshotAdminActions(t *testing.T) {
	fixture := newAdminFixture()
	service, seed := fixture.service, fixture.seed
	snapshot, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	fixture.tick()

	require.NoError(t, service.ResetSnapshotStatus(seed.ProjectID, snapshot.ID, "error"))
	reset, err := service.GetSnapshot(seed.ProjectID, snapshot.ID)
	require.NoError(t, err)
	foreign := service.ForceDeleteSnapshot("other", snapshot.ID)
	require.NoError(t, service.ResetSnapshotStatus(seed.ProjectID, snapshot.ID, "creating"))
	require.NoError(t, service.ForceDeleteSnapshot(seed.ProjectID, snapshot.ID))
	_, deleted := service.GetSnapshot(seed.ProjectID, snapshot.ID)

	assert.Equal(t, domain.StateError, reset.State)
	assert.Equal(t, fixture.now, reset.UpdatedAt)
	assert.ErrorIs(t, foreign, app.ErrSnapshotNotFound)
	assert.ErrorIs(t, deleted, app.ErrSnapshotNotFound)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L277-L322
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L83-L147
func TestBackupAdminActions(t *testing.T) {
	fixture := newAdminFixture()
	service, seed := fixture.service, fixture.seed
	full, err := service.CreateBackup(seed.ProjectID, seed.ID, app.BackupCreateOptions{})
	require.NoError(t, err)
	require.NoError(t, service.FinishBackupCreation(full.ID, false))
	incremental, err := service.CreateBackup(seed.ProjectID, seed.ID, app.BackupCreateOptions{Incremental: true})
	require.NoError(t, err)

	require.NoError(t, service.ResetBackupStatus(seed.ProjectID, incremental.ID, "error"))
	reset := fixture.backup(t, incremental.ID)
	withDependent := service.ForceDeleteBackup(seed.ProjectID, seed.ProjectID, full.ID)
	require.NoError(t, service.ForceDeleteBackup("admin", seed.ProjectID, full.ID))
	_, deleted := service.GetBackup(seed.ProjectID, full.ID)

	assert.Equal(t, domain.StateError, reset.State)
	assert.ErrorIs(t, withDependent, app.ErrBackupHasDependents)
	assert.ErrorIs(t, deleted, app.ErrBackupNotFound)
	assert.Equal(t, full.ID, fixture.backup(t, incremental.ID).ParentID)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L688-L703
func TestSummarizeAllCountsEveryProject(t *testing.T) {
	fixture := newAdminFixture()
	_, err := fixture.service.Create("other", "user", "", "", 3)
	require.NoError(t, err)

	all := fixture.service.SummarizeAll()
	own := fixture.service.Summarize(fixture.seed.ProjectID)

	assert.Equal(t, 2, all.Count)
	assert.Equal(t, 4, all.Size)
	assert.Equal(t, 1, own.Count)
}
