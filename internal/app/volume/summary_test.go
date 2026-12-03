package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2757-L2804
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L688-L703
func TestSummarizeCountsProjectVolumesInEveryStatus(t *testing.T) {
	fixture := newOwnershipFixture()
	service, seed := fixture.service, fixture.seed
	creating, err := service.CreateWithMetadata(seed.ProjectID, seed.UserID, "creating", "", 3,
		map[string]string{"tier": "gold", "env": "prod"})
	require.NoError(t, err)
	failed, err := service.CreateWithMetadata(seed.ProjectID, seed.UserID, "failed", "", 5,
		map[string]string{"tier": "bronze"})
	require.NoError(t, err)
	require.NoError(t, service.SetFailed(failed.ID, true))
	available, err := service.CreateWithMetadata(seed.ProjectID, seed.UserID, "available", "", 2,
		map[string]string{"tier": "gold", "owner": ""})
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(available.ID))
	deleted, err := service.CreateWithMetadata(seed.ProjectID, seed.UserID, "deleted", "", 7,
		map[string]string{"tier": "silver", "gone": "yes"})
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(deleted.ID))
	require.NoError(t, service.Delete(seed.ProjectID, deleted.ID))
	_, err = service.CreateWithMetadata(receiverProject, receiverUser, "foreign", "", 11,
		map[string]string{"tier": "platinum"})
	require.NoError(t, err)
	pending, err := service.Lookup(seed.ProjectID, creating.ID)
	require.NoError(t, err)
	require.Equal(t, domain.StateCreating, pending.State)

	summary := service.Summarize(seed.ProjectID)

	assert.Equal(t, app.VolumeSummary{
		Count: 4,
		Size:  11,
		Metadata: map[string][]string{
			"tier":  {"bronze", "gold"},
			"env":   {"prod"},
			"owner": {""},
		},
	}, summary)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2804
func TestSummarizeReportsZeroForProjectWithoutVolumes(t *testing.T) {
	fixture := newOwnershipFixture()

	summary := fixture.service.Summarize(receiverProject)

	assert.Equal(t, app.VolumeSummary{Metadata: map[string][]string{}}, summary)
}
