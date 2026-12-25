package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// interruptedServers runs a request while the servers swap a volume.
type interruptedServers struct {
	extendedServers
	interrupt func()
	swaps     int
}

func (s *interruptedServers) SwapMigratedVolume(domain.Volume, bool) bool {
	s.swaps++
	if s.swaps == 1 {
		s.interrupt()
	}
	return true
}

func TestASecondOutcomeWaitsForTheSwapOfAMigration(t *testing.T) {
	for name, failed := range map[string]bool{"complete": false, "fail": true} {
		t.Run(name, func(t *testing.T) {
			service, seed := newAttachedExtensionFixture(t)
			second := make(chan error, 1)
			servers := &interruptedServers{interrupt: func() {
				answered := make(chan struct{})
				go func() {
					second <- service.FinishMigration(seed.ID, failed)
					close(answered)
				}()
				select {
				case <-answered:
				case <-time.After(50 * time.Millisecond):
				}
			}}
			service.WithAttachedServers(servers)
			require.NoError(t, service.StartMigration(seed.ProjectID, seed.ID,
				app.MigrationRequest{Host: app.VolumeServiceHost}))

			first := service.FinishMigration(seed.ID, false)

			require.NoError(t, first)
			require.ErrorIs(t, <-second, app.ErrVolumeStateConflict)
			assert.Equal(t, 1, servers.swaps)
			migrated, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			assert.Equal(t, "success", migrated.MigrationStatus)
		})
	}
}

// Cinder restores the status of an in-use volume, whatever became of its attachments.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2598-L2645
func TestAMigrationSettlesWhatChangedDuringItsSwap(t *testing.T) {
	for _, test := range []struct {
		name      string
		interrupt func(*app.Service, domain.Volume) error
		err       error
		migration string
		state     domain.State
	}{
		{"detach", func(service *app.Service, seed domain.Volume) error {
			return service.ReleaseAttachment("server", seed.ID)
		}, nil, "success", domain.StateInUse},
		{"reset", func(service *app.Service, _ domain.Volume) error {
			service.Reset()
			return nil
		}, app.ErrVolumeStateConflict, "", domain.StateAvailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, seed := newAttachedExtensionFixture(t)
			service.WithAttachedServers(&interruptedServers{interrupt: func() {
				assert.NoError(t, test.interrupt(service, seed))
			}})
			require.NoError(t, service.StartMigration(seed.ProjectID, seed.ID,
				app.MigrationRequest{Host: app.VolumeServiceHost}))

			err := service.FinishMigration(seed.ID, false)

			require.ErrorIs(t, err, test.err)
			settled, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			assert.Equal(t, test.migration, settled.MigrationStatus)
			assert.Equal(t, test.state, settled.State)
			assert.Empty(t, settled.Attachments)
		})
	}
}
