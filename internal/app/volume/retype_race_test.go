package volume_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// swappingServers changes the volume while Block Storage waits for the swap.
type swappingServers struct {
	during func()
	seen   []domain.State
}

func (*swappingServers) VolumeExtended(string, []string) {}

func (s *swappingServers) SwapMigratedVolume(volume domain.Volume, _ bool) bool {
	s.seen = append(s.seen, volume.State)
	s.during()
	return true
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2602-L2604
func TestRetypeFinishesAfterTheVolumeChangedDuringTheSwap(t *testing.T) {
	for _, test := range []struct {
		name   string
		during func(t *testing.T, service *app.Service, volume domain.Volume)
		want   domain.State
	}{
		{"unchanged", func(*testing.T, *app.Service, domain.Volume) {}, domain.StateInUse},
		{"server deleted", func(t *testing.T, service *app.Service, volume domain.Volume) {
			require.NoError(t, service.Detach("server", volume.ID))
		}, domain.StateAvailable},
		{"sandbox reset", func(t *testing.T, service *app.Service, volume domain.Volume) {
			require.NoError(t, service.Detach("server", volume.ID))
			service.Reset()
		}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			seed := domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateAvailable}
			id := 64
			service := app.New(seed, time.Now, func() string {
				id++
				return fmt.Sprintf("%08x-0000-4000-8000-000000000000", id)
			})
			secret, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "secret", Public: true})
			require.NoError(t, err)
			provider, location, cipher := "plain", "front-end", "aes"
			_, err = service.CreateTypeEncryption(secret.ID, app.TypeEncryptionChange{
				Provider: &provider, ControlLocation: &location, SetCipher: true, Cipher: &cipher,
			})
			require.NoError(t, err)
			_, err = service.Attach(seed.ProjectID, "server", seed.ID)
			require.NoError(t, err)
			servers := &swappingServers{during: func() { test.during(t, service, seed) }}
			service.WithAttachedServers(servers)

			require.NoError(t, service.Retype(seed.ProjectID, seed.ID, secret.ID, true, false, nil))

			assert.Equal(t, []domain.State{domain.StateRetyping}, servers.seen)
			volume, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			if test.want == "" {
				assert.Equal(t, seed, volume)
				return
			}
			assert.Equal(t, test.want, volume.State)
			assert.Equal(t, secret.ID, volume.TypeID)
			assert.Equal(t, "success", volume.MigrationStatus)
		})
	}
}
