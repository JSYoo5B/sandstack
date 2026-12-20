package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func newMigrationService(state domain.State) (*app.Service, domain.Volume) {
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1, State: state}
	return app.New(seed, time.Now, func() string { return createdID }), seed
}

func TestMigrationChecksTheDestinationBeforeTheVolume(t *testing.T) {
	service, seed := newMigrationService(domain.StateError)

	for _, test := range []struct {
		name    string
		request app.MigrationRequest
		want    error
	}{
		{"cluster", app.MigrationRequest{Cluster: app.VolumeServiceHost}, app.MigrationHostError{Name: app.VolumeServiceHost}},
		{"other backend", app.MigrationRequest{Host: "sandstack@other#sandstack"},
			app.MigrationHostError{Name: "sandstack@other#sandstack"}},
		{"host without backend", app.MigrationRequest{Host: "sandstack"}, app.MigrationHostError{Name: "sandstack"}},
		{"service backend", app.MigrationRequest{Host: app.VolumeServiceHost}, app.ErrMigrationConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := service.StartMigration(seed.ProjectID, seed.ID, test.request)

			assert.Equal(t, test.want, err)
		})
	}
	assert.ErrorIs(t, service.StartMigration("other", seed.ID, app.MigrationRequest{Host: app.VolumeServiceHost}),
		app.ErrVolumeNotFound)
}

func TestMigrationRefusesSnapshotsAndTheCurrentPool(t *testing.T) {
	service, seed := newMigrationService(domain.StateAvailable)

	samePool := service.StartMigration(seed.ProjectID, seed.ID, app.MigrationRequest{Host: app.VolumeHost})
	_, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	withSnapshot := service.StartMigration(seed.ProjectID, seed.ID, app.MigrationRequest{Host: app.VolumeServiceHost})

	assert.ErrorIs(t, samePool, app.ErrMigrationConflict)
	assert.ErrorIs(t, withSnapshot, app.ErrMigrationConflict)
}

func TestMigrationLocksOnlyAvailableVolumesAndRestoresThem(t *testing.T) {
	for _, test := range []struct {
		state  domain.State
		lock   bool
		during domain.State
		failed bool
		status string
	}{
		{domain.StateAvailable, true, domain.StateMaintenance, false, "success"},
		{domain.StateAvailable, false, domain.StateAvailable, true, "error"},
		{domain.StateInUse, true, domain.StateInUse, false, "success"},
	} {
		t.Run(string(test.state), func(t *testing.T) {
			service, seed := newMigrationService(test.state)

			require.NoError(t, service.StartMigration(seed.ProjectID, seed.ID,
				app.MigrationRequest{Host: app.VolumeServiceHost, LockVolume: test.lock}))
			during, err := service.Lookup(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			repeated := service.StartMigration(seed.ProjectID, seed.ID, app.MigrationRequest{Host: app.VolumeServiceHost})
			deleted := service.Delete(seed.ProjectID, seed.ID)
			forceDeleted := service.ForceDeleteVolume(seed.ProjectID, seed.ID, false)
			require.NoError(t, service.FinishMigration(seed.ID, test.failed))
			after, err := service.Lookup(seed.ProjectID, seed.ID)
			require.NoError(t, err)

			assert.Equal(t, test.during, during.State)
			assert.Equal(t, "starting", during.MigrationStatus)
			assert.ErrorIs(t, repeated, app.ErrMigrationConflict)
			assert.Error(t, deleted)
			assert.ErrorIs(t, forceDeleted, app.ErrForceDeleteVolumeConflict)
			assert.Equal(t, test.state, after.State)
			assert.Equal(t, test.status, after.MigrationStatus)
			assert.ErrorIs(t, service.FinishMigration(seed.ID, false), app.ErrVolumeStateConflict)
		})
	}
}

func TestResetStatusWritesTheMigrationStatus(t *testing.T) {
	service, seed := newMigrationService(domain.StateAvailable)

	require.NoError(t, service.ResetVolumeStatus(seed.ProjectID, seed.ID, app.VolumeStatusReset{MigrationStatus: "migrating"}))
	migrating := service.StartMigration(seed.ProjectID, seed.ID, app.MigrationRequest{Host: app.VolumeServiceHost})
	require.NoError(t, service.ResetVolumeStatus(seed.ProjectID, seed.ID, app.VolumeStatusReset{MigrationStatus: "none"}))
	cleared := service.StartMigration(seed.ProjectID, seed.ID, app.MigrationRequest{Host: app.VolumeServiceHost})

	assert.ErrorIs(t, migrating, app.ErrMigrationConflict)
	assert.NoError(t, cleared)
}
