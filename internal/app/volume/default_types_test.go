package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/default_types.py#L42-L111
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L110-L240
func TestProjectDefaultTypeSelectsCreatedVolumeTypes(t *testing.T) {
	fixture := newBackupFixture(domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateAvailable})
	service, seed := fixture.service, fixture.seed
	gold, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "gold", Public: true})
	require.NoError(t, err)
	silver, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "silver", Public: true})
	require.NoError(t, err)

	_, missingDefaultErr := service.ProjectDefaultType(seed.ProjectID)
	byName, err := service.SetProjectDefaultType(seed.ProjectID, "gold")
	require.NoError(t, err)
	byID, err := service.SetProjectDefaultType("other", silver.ID)
	require.NoError(t, err)
	_, unknownNameErr := service.SetProjectDefaultType(seed.ProjectID, "bronze")
	_, unknownIDErr := service.SetProjectDefaultType(seed.ProjectID, "00000000-0000-4000-8000-0000000000ff")
	shown, err := service.ProjectDefaultType(seed.ProjectID)
	require.NoError(t, err)
	defaultView, err := service.GetVisibleVolumeType(app.TypeViewer{ProjectID: seed.ProjectID}, "default")
	require.NoError(t, err)
	otherView, err := service.GetVisibleVolumeType(app.TypeViewer{ProjectID: "elsewhere"}, "default")
	require.NoError(t, err)
	blank, err := service.CreateVolume(seed.ProjectID, seed.UserID, app.CreateRequest{Size: 1})
	require.NoError(t, err)
	cloned, err := service.CreateVolume(seed.ProjectID, seed.UserID, app.CreateRequest{SourceVolumeID: seed.ID})
	require.NoError(t, err)
	deleteErr := service.DeleteVolumeType(silver.ID)

	assert.ErrorIs(t, missingDefaultErr, app.ErrProjectDefaultTypeNotFound)
	assert.Equal(t, domain.ProjectDefaultType{ProjectID: seed.ProjectID, VolumeTypeID: gold.ID}, byName)
	assert.Equal(t, domain.ProjectDefaultType{ProjectID: "other", VolumeTypeID: silver.ID}, byID)
	assert.EqualError(t, unknownNameErr, "Volume type with name bronze could not be found.")
	assert.EqualError(t, unknownIDErr, "Volume type 00000000-0000-4000-8000-0000000000ff could not be found.")
	assert.Equal(t, byName, shown)
	assert.Equal(t, []domain.ProjectDefaultType{
		{ProjectID: "other", VolumeTypeID: silver.ID}, {ProjectID: seed.ProjectID, VolumeTypeID: gold.ID},
	}, service.ProjectDefaultTypes())
	assert.Equal(t, gold.ID, defaultView.ID)
	assert.Equal(t, app.StandardVolumeTypeName, otherView.Name)
	assert.Equal(t, gold.ID, blank.TypeID)
	assert.Equal(t, seed.TypeID, cloned.TypeID)
	assert.ErrorIs(t, deleteErr, app.ErrDefaultVolumeTypeDeletion)

	service.UnsetProjectDefaultType("other")
	unsetDeleteErr := service.DeleteVolumeType(silver.ID)
	service.Reset()

	assert.NoError(t, unsetDeleteErr)
	assert.Empty(t, service.ProjectDefaultTypes())
}
