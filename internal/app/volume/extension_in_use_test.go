package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func newAttachedExtensionFixture(t *testing.T) (*app.Service, domain.Volume) {
	t.Helper()
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", Size: 5, State: domain.StateAvailable}
	service := app.New(seed, time.Now, func() string { return createdID })
	_, err := service.Attach(seed.ProjectID, "server", seed.ID)
	require.NoError(t, err)
	return service, seed
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L271-L289
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1554-L1683
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L3036-L3043
func TestInUseExtensionReturnsAttachedVolumeToInUse(t *testing.T) {
	service, seed := newAttachedExtensionFixture(t)

	require.ErrorIs(t, service.StartExtension(seed.ProjectID, seed.ID, 8), app.ErrVolumeStateConflict)
	for _, size := range []int{0, seed.Size} {
		assert.ErrorIs(t, service.StartInUseExtension(seed.ProjectID, seed.ID, size), app.ErrInvalidExtensionSize)
	}
	assert.ErrorIs(t, service.StartInUseExtension("other", seed.ID, 8), app.ErrVolumeNotFound)
	require.NoError(t, service.StartInUseExtension(seed.ProjectID, seed.ID, 8))
	pending, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.Equal(t, domain.StateExtending, pending.State)
	assert.Equal(t, seed.Size, pending.Size)
	assert.ErrorIs(t, service.Detach("server", seed.ID), app.ErrVolumeStateConflict)

	require.NoError(t, service.FinishExtension(seed.ID, false))
	extended, err := service.Get(seed.ProjectID, seed.ID)

	require.NoError(t, err)
	assert.Equal(t, domain.StateInUse, extended.State)
	assert.Equal(t, 8, extended.Size)
	assert.Equal(t, pending.Attachments, extended.Attachments)
	require.NoError(t, service.Detach("server", seed.ID))
	detached, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StateAvailable, detached.State)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L3019-L3031
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L476-L485
func TestFailedInUseExtensionKeepsAttachment(t *testing.T) {
	service, seed := newAttachedExtensionFixture(t)
	require.NoError(t, service.StartInUseExtension(seed.ProjectID, seed.ID, 8))

	require.NoError(t, service.FinishExtension(seed.ID, true))
	failed, err := service.Get(seed.ProjectID, seed.ID)

	require.NoError(t, err)
	assert.Equal(t, domain.StateErrorExtending, failed.State)
	assert.Equal(t, seed.Size, failed.Size)
	assert.ErrorIs(t, service.Delete(seed.ProjectID, seed.ID), app.ErrVolumeStateConflict)

	require.NoError(t, service.SetFailed(seed.ID, false))
	cleared, err := service.Get(seed.ProjectID, seed.ID)

	require.NoError(t, err)
	assert.Equal(t, domain.StateInUse, cleared.State)
	assert.Equal(t, seed.Size, cleared.Size)
}

// Cinder finishes an extension by the attachments the volume has at the end.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3036-L3061
func TestInUseExtensionOutlivesAReleasedAttachment(t *testing.T) {
	service, seed := newAttachedExtensionFixture(t)
	require.NoError(t, service.StartInUseExtension(seed.ProjectID, seed.ID, 8))
	require.NoError(t, service.ReleaseAttachment("server", seed.ID))

	require.NoError(t, service.FinishExtension(seed.ID, false))
	extended, err := service.Get(seed.ProjectID, seed.ID)

	require.NoError(t, err)
	assert.Equal(t, domain.StateAvailable, extended.State)
	assert.Equal(t, 8, extended.Size)
	assert.ErrorIs(t, service.FinishExtension(seed.ID, false), app.ErrVolumeStateConflict)
}

func TestInUseExtensionOfAvailableVolumeReturnsToAvailable(t *testing.T) {
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", Size: 5, State: domain.StateAvailable}
	service := app.New(seed, time.Now, nil)

	require.NoError(t, service.StartInUseExtension(seed.ProjectID, seed.ID, 8))
	assert.ErrorIs(t, service.StartInUseExtension(seed.ProjectID, seed.ID, 9), app.ErrVolumeStateConflict)
	require.NoError(t, service.FinishExtension(seed.ID, false))
	extended, err := service.Get(seed.ProjectID, seed.ID)

	require.NoError(t, err)
	assert.Equal(t, domain.StateAvailable, extended.State)
	assert.Equal(t, 8, extended.Size)
}

type extendedServers struct {
	volumes *app.Service
	sizes   []int
	servers []string
}

func (e *extendedServers) VolumeExtended(volumeID string, serverIDs []string) {
	volume, _ := e.volumes.Lookup("project", volumeID)
	e.sizes = append(e.sizes, volume.Size)
	e.servers = append(e.servers, serverIDs...)
}

func (e *extendedServers) SwapMigratedVolume(domain.Volume, bool) bool { return true }

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3010-L3024
func TestFinishedExtensionNotifiesServersWithoutTheVolumeLock(t *testing.T) {
	service, seed := newAttachedExtensionFixture(t)
	notified := &extendedServers{volumes: service}
	service.WithAttachedServers(notified)

	require.NoError(t, service.StartInUseExtension(seed.ProjectID, seed.ID, 8))
	require.Empty(t, notified.servers)
	require.NoError(t, service.FinishExtension(seed.ID, false))

	service.WithCompletedOperations()
	require.NoError(t, service.StartInUseExtension(seed.ProjectID, seed.ID, 9))

	assert.Equal(t, []int{8, 9}, notified.sizes)
	assert.Equal(t, []string{"server", "server"}, notified.servers)
}
