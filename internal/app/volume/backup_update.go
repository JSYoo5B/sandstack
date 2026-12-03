package volume

import (
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

type BackupUpdate struct {
	Name        *domain.NullableText
	Description *domain.NullableText
	Metadata    map[string]string
}

func (s *Service) UpdateBackup(projectID, backupID string, changes BackupUpdate) (domain.Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	backup, ok := s.ownedBackup(projectID, backupID)
	if !ok {
		return domain.Backup{}, ErrBackupNotFound
	}
	if changes.Name == nil && changes.Description == nil && changes.Metadata == nil {
		return cloneBackup(backup), nil
	}
	if changes.Name != nil {
		backup.Name = *changes.Name
	}
	if changes.Description != nil {
		backup.Description = *changes.Description
	}
	if changes.Metadata != nil {
		backup.Metadata = maps.Clone(changes.Metadata)
	}
	backup.UpdatedAt = s.now().UTC()
	s.backups[backupID] = backup
	return cloneBackup(backup), nil
}
