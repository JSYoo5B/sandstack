package volume

import (
	"errors"
	"fmt"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrVolumeSourceBackupState = errors.New(
	"Invalid backup: Originating backup status must be one of 'available' values")

type VolumeSmallerThanBackupError struct {
	Size       int
	BackupSize int
}

func (e VolumeSmallerThanBackupError) Error() string {
	return fmt.Sprintf("Invalid input received: Volume size %dGB cannot be smaller than the backup size %dGB. "+
		"It must be >= backup size.", e.Size, e.BackupSize)
}

func (s *Service) createFromBackup(
	creator owner, typeID, backupID, name, description string,
	size int,
	metadata map[string]string,
) (domain.Volume, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	backup, ok := s.readableBackup(creator.projectID, creator.admin, backupID)
	if !ok {
		return domain.Volume{}, ErrBackupNotFound
	}
	if backup.State != domain.StateAvailable {
		return domain.Volume{}, ErrVolumeSourceBackupState
	}
	if size == 0 {
		size = backup.Size
	}
	if size < backup.Size {
		return domain.Volume{}, VolumeSmallerThanBackupError{Size: size, BackupSize: backup.Size}
	}
	volume, err := s.createVolume(creator, name, description, size, metadata, volumeSource{typeID: typeID})
	if err != nil {
		return domain.Volume{}, err
	}
	if s.volumes[volume.ID].Unscheduled {
		return volume, nil
	}
	backup.State = domain.StateRestoring
	backup.PendingRestores = append(slices.Clone(backup.PendingRestores), volume.ID)
	backup.RestoreVolumeID = volume.ID
	backup.UpdatedAt = s.now().UTC()
	s.backups[backupID] = backup
	if s.completesOperations {
		return volume, s.finishBackupRestoreLocked(backupID, false)
	}
	return volume, nil
}

// restoringBackupLocked finds the backup whose restore is to fill the volume.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/manager/create_volume.py#L1186-L1208
func (s *Service) restoringBackupLocked(volumeID string) (domain.Backup, bool) {
	for _, backup := range s.backups {
		if slices.Contains(backup.PendingRestores, volumeID) {
			return backup, true
		}
	}
	return domain.Backup{}, false
}
