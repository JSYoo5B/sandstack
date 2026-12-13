package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quotas.py#L43-L56
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quotas.py#L90-L137
func TestQuotaUpdateChecksUsageOnlyForStoredLimits(t *testing.T) {
	service := newTypeService()
	_, err := service.Create("project", "user", "", "", 1)
	require.NoError(t, err)

	require.NoError(t, service.UpdateQuotas("project", []app.QuotaChange{{Resource: "volumes", Limit: 1}}))
	below := service.UpdateQuotas("project", []app.QuotaChange{{Resource: "volumes", Limit: 1}})
	unlimited := service.UpdateQuotas("project", []app.QuotaChange{{Resource: "volumes", Limit: -1}})
	text := service.UpdateQuotas("project", []app.QuotaChange{{Resource: "snapshots", Limit: 3, Text: true}})
	perVolume := service.UpdateQuotas("project", []app.QuotaChange{{Resource: "per_volume_gigabytes", Limit: 5, Text: true}})

	assert.Equal(t, app.QuotaBelowUsageError{Resource: "volumes", Usage: 2, Limit: 1}, below)
	assert.Equal(t, "Quota volumes limit must be equal or greater than existing resources. "+
		"Current usage is 2 and the requested limit is 1.", below.Error())
	assert.NoError(t, unlimited)
	assert.ErrorIs(t, text, app.ErrQuotaValueNotComparable)
	assert.NoError(t, perVolume)
	assert.Contains(t, service.Quotas("project"), app.QuotaItem{Resource: "per_volume_gigabytes", Limit: 5})
	assert.Contains(t, service.Quotas("project"), app.QuotaItem{Resource: "volumes", Limit: -1, InUse: 2})

	service.DeleteQuotas("project")

	assert.Equal(t, service.QuotaDefaults()[0].Limit, service.Quotas("project")[0].Limit)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L657-L710
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota_utils.py#L90-L150
func TestCreatesEnforceStoredQuotaLimits(t *testing.T) {
	service := newTypeService()
	require.NoError(t, service.UpdateQuotas("project", []app.QuotaChange{
		{Resource: "per_volume_gigabytes", Limit: 5}, {Resource: "gigabytes", Limit: 5},
		{Resource: "volumes_standard", Limit: 2}, {Resource: "snapshots", Limit: 0},
		{Resource: "backups", Limit: 0},
	}))

	_, tooLarge := service.Create("project", "user", "", "", 6)
	_, overGigabytes := service.Create("project", "user", "", "", 5)
	volume, err := service.Create("project", "user", "", "", 1)
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(volume.ID))
	_, overTyped := service.Create("project", "user", "", "", 1)
	_, overSnapshots := service.CreateSnapshot("project", volume.ID, app.SnapshotCreateOptions{})
	_, overBackups := service.CreateBackup("project", volume.ID, app.BackupCreateOptions{})
	_, otherProject := service.Create("other", "user", "", "", 6)

	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeSizeExceedsLimit",
		Message: "Requested volume size 6G is larger than maximum allowed limit 5G."}, tooLarge)
	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeSizeExceedsAvailableQuota",
		Message: "Requested volume or snapshot exceeds allowed gigabytes quota. " +
			"Requested 5G, quota is 5G and 1G has been consumed."}, overGigabytes)
	assert.Equal(t, app.QuotaExceededError{Kind: "VolumeLimitExceeded",
		Message: "Maximum number of volumes allowed (2) exceeded for quota 'volumes_standard'."}, overTyped)
	assert.Equal(t, app.QuotaExceededError{Kind: "SnapshotLimitExceeded",
		Message: "Maximum number of snapshots allowed (0) exceeded"}, overSnapshots)
	assert.Equal(t, app.QuotaExceededError{Kind: "BackupLimitExceeded",
		Message: "Maximum number of backups allowed (0) exceeded"}, overBackups)
	assert.NoError(t, otherProject)
}
