package volume

import (
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

type TextUpdate struct {
	Name        *domain.NullableText
	Description *domain.NullableText
}

// VolumeUpdate replaces the volume's user metadata when Metadata is non-nil.
type VolumeUpdate struct {
	TextUpdate
	Metadata map[string]string
}

// Update returns the changed volume and the update time it had before.
func (s *Service) Update(projectID, volumeID string, changes VolumeUpdate) (domain.Volume, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return domain.Volume{}, time.Time{}, ErrVolumeNotFound
	}
	if volume.State == domain.StateMaintenance {
		return domain.Volume{}, time.Time{}, ErrVolumeInMaintenance
	}
	before := volume
	if changes.Name != nil {
		volume.Name = *changes.Name
	}
	if changes.Description != nil {
		volume.Description = *changes.Description
	}
	if volume.Name != before.Name || volume.Description != before.Description {
		volume.UpdatedAt = s.now().UTC()
	}
	if changes.Metadata != nil {
		volume.Metadata = copyMetadata(changes.Metadata)
	}
	s.volumes[volumeID] = volume
	return cloneVolume(volume), before.UpdatedAt, nil
}
