package volume

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrVolumeHasNoSnapshots = errors.New("volume has no snapshots")
	ErrSnapshotNotLatest    = errors.New("snapshot is not the latest snapshot of the volume")
	ErrRevertSizeMismatch   = errors.New("volume size differs from the latest snapshot size")
)

func (s *Service) RevertToSnapshot(projectID, volumeID string, snapshotID *string) error {
	return s.RevertToSnapshotAuthorized(projectID, volumeID, snapshotID, false, nil)
}

func (s *Service) RevertToSnapshotAuthorized(
	projectID, volumeID string, snapshotID *string, admin bool, authorize func() error,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	latest, found := s.latestSnapshot(projectID, admin, volumeID)
	if !found {
		return ErrVolumeHasNoSnapshots
	}
	if snapshotID == nil || *snapshotID != latest.ID {
		return ErrSnapshotNotLatest
	}
	if volume.Size != latest.Size {
		return ErrRevertSizeMismatch
	}
	if authorize != nil {
		if err := authorize(); err != nil {
			return err
		}
	}
	if volume.State != domain.StateAvailable {
		return ErrVolumeStateConflict
	}
	now := s.now().UTC()
	volume.UpdatedAt = now
	if latest.State != domain.StateAvailable {
		volume.State = domain.StateReverting
		s.volumes[volumeID] = volume
		return ErrSnapshotStateConflict
	}
	s.volumes[volumeID] = volume
	latest.UpdatedAt = now
	s.snapshots[latest.ID] = latest
	return nil
}

// FinishRevert applies a terminal outcome to a volume left reverting, as
// Cinder's volume manager does.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1201-L1239
func (s *Service) FinishRevert(volumeID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok {
		return ErrVolumeNotFound
	}
	if volume.State != domain.StateReverting {
		return ErrVolumeStateConflict
	}
	state := domain.StateAvailable
	if failed {
		state = domain.StateError
	}
	s.updateState(volume, state)
	return nil
}

func (s *Service) latestSnapshot(projectID string, admin bool, volumeID string) (domain.Snapshot, bool) {
	var latest domain.Snapshot
	found := false
	for _, snapshot := range s.snapshots {
		if !admin && snapshot.ProjectID != projectID || snapshot.VolumeID != volumeID {
			continue
		}
		if !found || snapshotSortColumns.compare(snapshot, latest, SortCreatedAtDescending) < 0 {
			latest = snapshot
			found = true
		}
	}
	return latest, found
}
