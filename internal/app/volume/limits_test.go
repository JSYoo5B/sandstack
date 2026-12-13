package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/quota.py#L35-L55
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L579-L668
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/contrib/used_limits.py#L27-L58
func TestLimitsCountOnlyTheProjectsResources(t *testing.T) {
	fixture := newOwnershipFixture()
	service, seed := fixture.service, fixture.seed
	owned, err := service.Create(receiverProject, receiverUser, "receiver volume", "", 2)
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(owned.ID))
	snapshot, err := service.CreateSnapshot(receiverProject, owned.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
	_, err = service.CreateBackup(receiverProject, owned.ID, app.BackupCreateOptions{})
	require.NoError(t, err)

	receiver := service.Limits(receiverProject)
	primary := service.Limits(seed.ProjectID)
	unknown := service.Limits("unknown")

	assert.Equal(t, domain.Limits{
		MaxVolumes:         10,
		MaxSnapshots:       10,
		MaxGigabytes:       1000,
		MaxBackups:         10,
		MaxBackupGigabytes: 1000,
		Usage: domain.Usage{
			Volumes:         1,
			Gigabytes:       4,
			Snapshots:       1,
			Backups:         1,
			BackupGigabytes: 2,
		},
	}, receiver)
	assert.Equal(t, domain.Usage{Volumes: 1, Gigabytes: 1}, primary.Usage)
	assert.Equal(t, domain.Usage{}, unknown.Usage)
}

// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L2068-L2096
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L4086-L4116
func TestLimitsReleaseUsageOfDeletedResources(t *testing.T) {
	fixture := newOwnershipFixture()
	service, seed := fixture.service, fixture.seed
	snapshot, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
	require.Equal(t, domain.Usage{Volumes: 1, Gigabytes: 2, Snapshots: 1}, service.Limits(seed.ProjectID).Usage)

	require.NoError(t, service.DeleteSnapshot(seed.ProjectID, snapshot.ID))
	require.NoError(t, service.Delete(seed.ProjectID, seed.ID))
	released := service.Limits(seed.ProjectID)

	assert.Equal(t, domain.Usage{}, released.Usage)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/limits.py#L27-L49
func TestLimitsReportStoredQuotaLimits(t *testing.T) {
	fixture := newOwnershipFixture()
	service, seed := fixture.service, fixture.seed
	require.NoError(t, service.UpdateQuotas(seed.ProjectID, []app.QuotaChange{
		{Resource: "volumes", Limit: 3}, {Resource: "backup_gigabytes", Limit: -1},
	}))

	limits := service.Limits(seed.ProjectID)
	other := service.Limits(receiverProject)

	assert.Equal(t, 3, limits.MaxVolumes)
	assert.Equal(t, -1, limits.MaxBackupGigabytes)
	assert.Equal(t, app.DefaultQuotaGigabytes, limits.MaxGigabytes)
	assert.Equal(t, app.DefaultQuotaVolumes, other.MaxVolumes)
}
