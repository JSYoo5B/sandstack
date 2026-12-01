package volume

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrSnapshotDetailUnavailable = errors.New("snapshot detail temporarily unavailable")

// GetSnapshotDetail consumes one pending failure after checking live ownership.
// GetSnapshot remains independent for metadata and internal snapshot lookups.
func (s *Service) GetSnapshotDetail(projectID, snapshotID string) (domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot, ok := s.ownedSnapshot(projectID, snapshotID)
	if !ok {
		return domain.Snapshot{}, ErrSnapshotNotFound
	}
	if _, pending := s.unavailableSnapshotDetails[snapshotID]; pending {
		delete(s.unavailableSnapshotDetails, snapshotID)
		return domain.Snapshot{}, ErrSnapshotDetailUnavailable
	}
	return cloneSnapshot(snapshot), nil
}

// SetSnapshotUnavailableDetail arms or cancels one snapshot detail failure.
// Repeated enables keep one pending failure until an authorized detail read.
func (s *Service) SetSnapshotUnavailableDetail(snapshotID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.snapshots[snapshotID]; !exists {
		return ErrSnapshotNotFound
	}
	if enabled {
		s.unavailableSnapshotDetails[snapshotID] = struct{}{}
	} else {
		delete(s.unavailableSnapshotDetails, snapshotID)
	}
	return nil
}
