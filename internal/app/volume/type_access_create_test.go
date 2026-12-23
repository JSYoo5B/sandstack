package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestMembersNeedAccessToAPrivateDefaultVolumeType(t *testing.T) {
	now := time.Date(2026, time.December, 3, 9, 0, 0, 0, time.UTC)
	service := app.New(domain.Volume{ID: fixtureID, ProjectID: "p", State: domain.StateAvailable},
		func() time.Time { return now }, func() string { return createdID })
	volumeType, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "hidden"})
	require.NoError(t, err)
	_, err = service.SetProjectDefaultType("p", volumeType.ID)
	require.NoError(t, err)
	private := false
	_, err = service.UpdateVolumeType(volumeType.ID, app.VolumeTypeUpdate{Public: &private})
	require.NoError(t, err)

	_, refused := service.CreateVolume("p", "user", app.CreateRequest{Size: 1})
	require.NoError(t, service.AddVolumeTypeAccess(volumeType.ID, "p"))
	created, err := service.CreateVolume("p", "user", app.CreateRequest{Size: 1})

	assert.Equal(t, app.HiddenVolumeTypeError{ID: volumeType.ID}, refused)
	require.NoError(t, err)
	assert.Equal(t, volumeType.ID, created.TypeID)
}
