package volume

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// swapOnServers reports whether the attached servers moved to the destination of
// a migration. The caller must not hold the volume lock. Nova refuses a host or a
// server on which it did not attach the volume.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2464-L2485
func (s *Service) swapOnServers(volume domain.Volume, luks bool) bool {
	if slices.ContainsFunc(volume.Attachments, func(a domain.Attachment) bool { return !a.Compute() }) {
		return false
	}
	if len(volume.Attachments) == 0 {
		return true
	}
	if s.servers == nil {
		return !luks
	}
	return s.servers.SwapMigratedVolume(volume, luks)
}

// completeMigration settles one migration at a time, so that a second outcome
// finds the first one applied instead of swapping the volume again. Servers take
// Compute's lock during the swap, so no caller may hold it here.
func (s *Service) completeMigration(volumeID string, failed bool) error {
	s.migrationSwaps.Lock()
	defer s.migrationSwaps.Unlock()
	s.mu.RLock()
	volume, ok := s.volumes[volumeID]
	volume = cloneVolume(volume)
	_, pending := s.migrations[volumeID]
	s.mu.RUnlock()
	if ok && !failed && (pending || volume.MigrationStatus == migrationStarting) {
		failed = !s.swapOnServers(volume, s.UsesLUKS(volumeID))
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finishMigrationLocked(volumeID, failed)
}
