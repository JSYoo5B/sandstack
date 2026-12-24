package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const cinderDefaultTypeID = "6f0c2b8e-4d1a-4e7b-9c35-2a8f1d7e5b90"

func TestDefaultVolumeTypeResolvesByAliasAndID(t *testing.T) {
	createdAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "project"}
	service := app.New(seed, func() time.Time { return createdAt }, nil)

	defaultType, err := service.GetVolumeType("default")
	require.NoError(t, err)
	assert.Equal(t, domain.VolumeType{
		ID:        "3190e22a-9606-4cf7-b9bd-4eb5af3dc601",
		Name:      "standard",
		Public:    true,
		CreatedAt: createdAt,
	}, defaultType)
	byID, err := service.GetVolumeType(defaultType.ID)
	require.NoError(t, err)
	assert.Equal(t, defaultType, byID)

	for _, id := range []string{"missing", "standard", "__DEFAULT__"} {
		_, err = service.GetVolumeType(id)
		assert.ErrorIs(t, err, app.ErrVolumeTypeNotFound)
	}
}

func TestCinderDefaultVolumeTypeIsReadableByID(t *testing.T) {
	createdAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "project"}
	service := app.New(seed, func() time.Time { return createdAt }, nil)

	cinderDefault, err := service.GetVolumeType(cinderDefaultTypeID)

	require.NoError(t, err)
	description := "Default Volume Type"
	assert.Equal(t, domain.VolumeType{
		ID:          cinderDefaultTypeID,
		Name:        "__DEFAULT__",
		Description: &description,
		Public:      true,
		CreatedAt:   createdAt,
	}, cinderDefault)
}
