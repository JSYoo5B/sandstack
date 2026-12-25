package volume

import (
	"errors"
	"fmt"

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
	backup.RestorePending = true
	backup.RestoreVolumeID = volume.ID
	backup.UpdatedAt = s.now().UTC()
	s.backups[backupID] = backup
	if s.completesOperations {
		return volume, s.finishBackupRestoreLocked(backupID, false)
	}
	return volume, nil
}
