package volume

import domain "github.com/JSYoo5B/sandstack/internal/domain/volume"

const (
	DefaultQuotaVolumes         = 10
	DefaultQuotaSnapshots       = 10
	DefaultQuotaGigabytes       = 1000
	DefaultQuotaBackups         = 10
	DefaultQuotaBackupGigabytes = 1000
)

// Limits returns the default quotas and the project's usage.
func (s *Service) Limits(projectID string) domain.Limits {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var usage domain.Usage
	for _, volume := range s.volumes {
		if volume.ProjectID == projectID {
			usage.Volumes++
			usage.Gigabytes += volume.Size
		}
	}
	for _, snapshot := range s.snapshots {
		if snapshot.ProjectID == projectID {
			usage.Snapshots++
			usage.Gigabytes += snapshot.Size
		}
	}
	for _, backup := range s.backups {
		if backup.ProjectID == projectID {
			usage.Backups++
			usage.BackupGigabytes += backup.Size
		}
	}
	return domain.Limits{
		MaxVolumes:         DefaultQuotaVolumes,
		MaxSnapshots:       DefaultQuotaSnapshots,
		MaxGigabytes:       DefaultQuotaGigabytes,
		MaxBackups:         DefaultQuotaBackups,
		MaxBackupGigabytes: DefaultQuotaBackupGigabytes,
		Usage:              usage,
	}
}
