package volume

import domain "github.com/JSYoo5B/sandstack/internal/domain/volume"

const (
	DefaultQuotaVolumes         = 10
	DefaultQuotaSnapshots       = 10
	DefaultQuotaGigabytes       = 1000
	DefaultQuotaBackups         = 10
	DefaultQuotaBackupGigabytes = 1000
)

// Limits returns the project's quota limits and usage.
func (s *Service) Limits(projectID string) domain.Limits {
	s.mu.RLock()
	defer s.mu.RUnlock()
	counts := s.quotaUsageLocked(projectID)
	return domain.Limits{
		MaxVolumes:         s.quotaLimitLocked(projectID, "volumes"),
		MaxSnapshots:       s.quotaLimitLocked(projectID, "snapshots"),
		MaxGigabytes:       s.quotaLimitLocked(projectID, "gigabytes"),
		MaxBackups:         s.quotaLimitLocked(projectID, "backups"),
		MaxBackupGigabytes: s.quotaLimitLocked(projectID, "backup_gigabytes"),
		Usage: domain.Usage{
			Volumes: counts["volumes"], Snapshots: counts["snapshots"], Gigabytes: counts["gigabytes"],
			Backups: counts["backups"], BackupGigabytes: counts["backup_gigabytes"],
		},
	}
}
