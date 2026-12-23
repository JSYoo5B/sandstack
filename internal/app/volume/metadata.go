package volume

import (
	"errors"
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrMetadataKeyNotFound = errors.New("metadata key not found")

// GetVolumeMetadata reads metadata independently of volume detail faults.
func (s *Service) GetVolumeMetadata(projectID, volumeID string) (map[string]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return nil, ErrVolumeNotFound
	}
	return copyMetadata(volume.Metadata), nil
}

// ReplaceVolumeMetadata changes only the metadata on the scoped volume.
func (s *Service) ReplaceVolumeMetadata(
	projectID, volumeID string,
	metadata map[string]string,
) (map[string]string, error) {
	return s.writeVolumeMetadata(projectID, volumeID, metadata, true)
}

// MergeVolumeMetadata adds or overwrites supplied keys on the scoped volume.
func (s *Service) MergeVolumeMetadata(
	projectID, volumeID string,
	metadata map[string]string,
) (map[string]string, error) {
	return s.writeVolumeMetadata(projectID, volumeID, metadata, false)
}

func (s *Service) writeVolumeMetadata(
	projectID, volumeID string,
	metadata map[string]string,
	replace bool,
) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return nil, ErrVolumeNotFound
	}
	if err := checkMetadataWritable("Updating", volume.State); err != nil {
		return nil, err
	}
	// Stored metadata maps are immutable, including maps observed by list readers.
	switch {
	case replace:
		volume.Metadata = copyMetadata(metadata)
	case len(metadata) == 0:
		return copyMetadata(volume.Metadata), nil
	default:
		volume.Metadata = copyMetadata(volume.Metadata)
		maps.Copy(volume.Metadata, metadata)
	}
	s.volumes[volumeID] = volume
	return maps.Clone(volume.Metadata), nil
}

func copyMetadata(metadata map[string]string) map[string]string {
	copied := make(map[string]string, len(metadata))
	maps.Copy(copied, metadata)
	return copied
}

func cloneVolume(volume domain.Volume) domain.Volume {
	volume.Metadata = maps.Clone(volume.Metadata)
	volume.AdminMetadata = maps.Clone(volume.AdminMetadata)
	volume.ImageMetadata = maps.Clone(volume.ImageMetadata)
	volume.Attachments = slices.Clone(volume.Attachments)
	return volume
}

// DeleteVolumeMetadataKey removes one user metadata key from the scoped volume.
func (s *Service) DeleteVolumeMetadataKey(projectID, volumeID, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if _, ok := volume.Metadata[key]; !ok {
		return ErrMetadataKeyNotFound
	}
	if err := checkMetadataWritable("Deleting", volume.State); err != nil {
		return err
	}
	volume.Metadata = copyMetadata(volume.Metadata)
	delete(volume.Metadata, key)
	s.volumes[volumeID] = volume
	return nil
}
