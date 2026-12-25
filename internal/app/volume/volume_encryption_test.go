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

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/driver.py#L175-L247
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L3071-L3200
func TestRetypeAndRestoreFollowVolumeEncryption(t *testing.T) {
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateAvailable}
	id := 64
	service := app.New(seed, time.Now, func() string {
		id++
		return fmt.Sprintf("%08x-0000-4000-8000-000000000000", id)
	})
	secret, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "secret", Public: true})
	require.NoError(t, err)
	provider, location, cipher := "luks", "front-end", "aes-xts-plain64"
	_, err = service.CreateTypeEncryption(secret.ID, app.TypeEncryptionChange{
		Provider: &provider, ControlLocation: &location, SetCipher: true, Cipher: &cipher,
	})
	require.NoError(t, err)
	backUp := func() domain.Backup {
		backup, err := service.CreateBackup(seed.ProjectID, seed.ID, app.BackupCreateOptions{})
		require.NoError(t, err)
		require.NoError(t, service.FinishBackupCreation(backup.ID, false))
		return backup
	}
	restore := func(backupID, volumeID string) domain.Volume {
		restored, err := service.RestoreBackup(seed.ProjectID, "user", backupID, volumeID, nil)
		require.NoError(t, err)
		require.NoError(t, service.FinishBackupRestore(backupID, false))
		volume, err := service.Get(seed.ProjectID, restored.VolumeID)
		require.NoError(t, err)
		return volume
	}
	plain := backUp()

	require.NoError(t, service.Retype(seed.ProjectID, seed.ID, secret.ID, false, false, nil))
	refused, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	require.NoError(t, service.Retype(seed.ProjectID, seed.ID, secret.ID, true, false, nil))
	migrated, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	encrypted := backUp()
	elsewhere := restore(encrypted.ID, "")
	sameType := restore(encrypted.ID, seed.ID)
	overwritten := restore(plain.ID, seed.ID)

	assert.Empty(t, refused.TypeID)
	assert.Empty(t, refused.EncryptionKeyID)
	assert.Empty(t, refused.MigrationStatus)
	assert.Equal(t, secret.ID, migrated.TypeID)
	assert.Equal(t, app.FixedEncryptionKeyID, migrated.EncryptionKeyID)
	assert.Equal(t, "success", migrated.MigrationStatus)
	assert.Equal(t, domain.StateErrorRestoring, elsewhere.State)
	assert.Equal(t, domain.StateAvailable, sameType.State)
	assert.Equal(t, app.FixedEncryptionKeyID, sameType.EncryptionKeyID)
	assert.Equal(t, domain.StateAvailable, overwritten.State)
	assert.Empty(t, overwritten.EncryptionKeyID)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/driver.py#L2481-L2490
func TestRetypeOfAttachedVolumeRefusesLUKSSwap(t *testing.T) {
	for _, test := range []struct {
		provider  string
		swapped   bool
		migration string
	}{
		{"luks", false, "error"},
		{"plain", true, "success"},
	} {
		t.Run(test.provider, func(t *testing.T) {
			seed := domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateAvailable}
			id := 64
			service := app.New(seed, time.Now, func() string {
				id++
				return fmt.Sprintf("%08x-0000-4000-8000-000000000000", id)
			})
			secret, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "secret", Public: true})
			require.NoError(t, err)
			_, err = service.Attach(seed.ProjectID, "server", seed.ID)
			require.NoError(t, err)
			location, cipher := "front-end", "aes"
			_, err = service.CreateTypeEncryption(secret.ID, app.TypeEncryptionChange{
				Provider: &test.provider, ControlLocation: &location, SetCipher: true, Cipher: &cipher,
			})
			require.NoError(t, err)

			require.NoError(t, service.Retype(seed.ProjectID, seed.ID, secret.ID, true, false, nil))
			volume, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)

			assert.Equal(t, test.swapped, volume.TypeID == secret.ID)
			assert.Equal(t, test.swapped, volume.EncryptionKeyID != "")
			assert.Equal(t, test.migration, volume.MigrationStatus)
			assert.Equal(t, domain.StateInUse, volume.State)
		})
	}
}
