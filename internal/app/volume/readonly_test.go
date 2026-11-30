package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestSetReadOnlyStoresCinderAdminMetadata(t *testing.T) {
	updatedAt := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "project", State: domain.StateAvailable, UpdatedAt: updatedAt,
		Metadata: map[string]string{"readonly": "user value"},
	}
	service := app.New(seed, func() time.Time { return updatedAt.Add(time.Hour) }, nil)

	require.NoError(t, service.SetReadOnly(seed.ProjectID, seed.ID, true))
	readOnly, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	require.NoError(t, service.SetReadOnly(seed.ProjectID, seed.ID, false))
	writable, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	want := seed
	want.AdminMetadata = map[string]string{"readonly": "True"}
	assert.Equal(t, want, readOnly)
	want.AdminMetadata = map[string]string{"readonly": "False"}
	assert.Equal(t, want, writable)
}

func TestSetReadOnlyRejectsMissingForeignAndUnavailableVolumes(t *testing.T) {
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateInUse}
	service := app.New(seed, time.Now, nil)

	foreignErr := service.SetReadOnly("foreign", seed.ID, true)
	missingErr := service.SetReadOnly(seed.ProjectID, "missing", true)
	stateErr := service.SetReadOnly(seed.ProjectID, seed.ID, true)

	assert.ErrorIs(t, foreignErr, app.ErrVolumeNotFound)
	assert.ErrorIs(t, missingErr, app.ErrVolumeNotFound)
	assert.ErrorIs(t, stateErr, app.ErrVolumeStateConflict)
	assert.EqualError(t, stateErr, "Volume "+fixtureID+
		" status must be available to update readonly flag, but current status is: in-use.")
	unchanged, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, seed, unchanged)
}
