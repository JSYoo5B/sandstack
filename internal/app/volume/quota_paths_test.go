package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func setQuotas(t *testing.T, service *app.Service, projectID string, changes ...app.QuotaChange) {
	t.Helper()
	require.NoError(t, service.UpdateQuotas(projectID, changes))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1554-L1663
func TestExtendEnforcesQuotaWithoutChangingTheVolume(t *testing.T) {
	fixture := newAdminFixture()
	service, seed := fixture.service, fixture.seed
	gold, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "gold", Public: true})
	require.NoError(t, err)
	require.NoError(t, service.Retype(seed.ProjectID, seed.ID, gold.ID, false, false, nil))
	setQuotas(t, service, seed.ProjectID,
		app.QuotaChange{Resource: "per_volume_gigabytes", Limit: 4},
		app.QuotaChange{Resource: "gigabytes_gold", Limit: 2},
		app.QuotaChange{Resource: "gigabytes", Limit: 100})

	perVolume := service.StartExtension(seed.ProjectID, seed.ID, 5)
	typed := service.StartExtension(seed.ProjectID, seed.ID, 3)
	volume := fixture.volume(t, seed.ID)
	allowed := service.StartExtension(seed.ProjectID, seed.ID, 2)

	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeSizeExceedsLimit",
		Message: "Requested volume size 5G is larger than maximum allowed limit 4G."}, perVolume)
	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeSizeExceedsAvailableQuota",
		Message: "Requested volume or snapshot exceeds allowed gigabytes quota. " +
			"Requested 2G, quota is 100G and 1G has been consumed."}, typed)
	assert.Equal(t, domain.StateAvailable, volume.State)
	assert.Equal(t, 1, volume.Size)
	assert.NoError(t, allowed)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1883-L2004
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota_utils.py#L27-L144
func TestRetypeReservesPerTypeQuotaForTheVolumeAndSnapshots(t *testing.T) {
	fixture := newAdminFixture()
	service, seed := fixture.service, fixture.seed
	gold, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "gold", Public: true})
	require.NoError(t, err)
	snapshot, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
	setQuotas(t, service, seed.ProjectID, app.QuotaChange{Resource: "gigabytes_gold", Limit: 1})

	overGigabytes := service.Retype(seed.ProjectID, seed.ID, "gold", false, false, nil)
	setQuotas(t, service, seed.ProjectID,
		app.QuotaChange{Resource: "gigabytes_gold", Limit: -1}, app.QuotaChange{Resource: "snapshots_gold", Limit: 0})
	overSnapshots := service.Retype(seed.ProjectID, seed.ID, "gold", false, false, nil)
	setQuotas(t, service, seed.ProjectID, app.QuotaChange{Resource: "volumes_gold", Limit: 0})
	overVolumes := service.Retype(seed.ProjectID, seed.ID, gold.ID, false, false, nil)

	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeSizeExceedsAvailableQuota",
		Message: "Requested volume or snapshot exceeds allowed gigabytes_gold quota. " +
			"Requested 1G, quota is 1G and 0G has been consumed."}, overGigabytes)
	assert.Equal(t, app.QuotaExceededError{Kind: "UnexpectedOverQuota",
		Message: "Unexpected over quota on snapshots_gold."}, overSnapshots)
	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeLimitExceeded",
		Message: "Maximum number of volumes allowed (0) exceeded for quota 'volumes_gold'."}, overVolumes)
	assert.Equal(t, "standard", service.VolumeTypeName(fixture.volume(t, seed.ID).TypeID))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L199-L351
func TestTransferAcceptMovesUsageOnlyWithinQuota(t *testing.T) {
	fixture := newAdminFixture()
	service, seed := fixture.service, fixture.seed
	snapshot, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
	created, err := service.CreateTransfer(seed.ProjectID, seed.ID, nil, false, false)
	require.NoError(t, err)
	setQuotas(t, service, "recipient",
		app.QuotaChange{Resource: "gigabytes", Limit: 1}, app.QuotaChange{Resource: "per_volume_gigabytes", Limit: 0})

	perVolume := acceptTransfer(service, created)
	setQuotas(t, service, "recipient", app.QuotaChange{Resource: "per_volume_gigabytes", Limit: -1})
	snapshotGigabytes := acceptTransfer(service, created)
	held := fixture.volume(t, seed.ID)
	setQuotas(t, service, "recipient", app.QuotaChange{Resource: "gigabytes", Limit: 2})
	accepted := acceptTransfer(service, created)

	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeSizeExceedsLimit",
		Message: "Requested volume size 1G is larger than maximum allowed limit 0G."}, perVolume)
	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeSizeExceedsAvailableQuota",
		Message: "Requested volume or snapshot exceeds allowed gigabytes quota. " +
			"Requested 1G, quota is 1G and 1G has been consumed."}, snapshotGigabytes)
	assert.Equal(t, domain.StateAwaitingTransfer, held.State)
	assert.Equal(t, seed.ProjectID, held.ProjectID)
	assert.NoError(t, accepted)
	assert.Equal(t, 2, service.Limits("recipient").Usage.Gigabytes)
	assert.Zero(t, service.Limits(seed.ProjectID).Usage.Gigabytes)
}

func acceptTransfer(service *app.Service, created app.CreatedTransfer) error {
	_, err := service.AcceptTransfer("recipient", "user", created.Transfer.ID, created.AuthKey, false)
	return err
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L371-L446
func TestRestoreToANewVolumeEnforcesVolumeQuota(t *testing.T) {
	fixture := newAdminFixture()
	service, seed := fixture.service, fixture.seed
	backup, err := service.CreateBackup(seed.ProjectID, seed.ID, app.BackupCreateOptions{})
	require.NoError(t, err)
	require.NoError(t, service.FinishBackupCreation(backup.ID, false))
	setQuotas(t, service, seed.ProjectID, app.QuotaChange{Resource: "volumes", Limit: 1})

	_, overVolumes := service.RestoreBackup(seed.ProjectID, "user", backup.ID, "", nil)

	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeLimitExceeded",
		Message: "Maximum number of volumes allowed (1) exceeded for quota 'volumes'."}, overVolumes)
	assert.Equal(t, domain.StateAvailable, fixture.backup(t, backup.ID).State)
	assert.Equal(t, 1, service.Limits(seed.ProjectID).Usage.Volumes)

	restore, err := service.RestoreBackup(seed.ProjectID, "user", backup.ID, seed.ID, nil)

	require.NoError(t, err)
	assert.Equal(t, seed.ID, restore.VolumeID)
}
