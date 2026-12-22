package volume

import (
	"errors"
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const imageIDMetadataKey = "image_id"

var ErrVolumeImageMetadataNotFound = errors.New("the volume has no image metadata")

// publishImageMetadata adds the metadata captured for provisioning to the volume.
func publishImageMetadata(volume *domain.Volume) {
	if len(volume.PendingImageMetadata) > 0 {
		volume.ImageMetadata = mergedImageMetadata(volume.ImageMetadata, volume.PendingImageMetadata)
	}
	volume.PendingImageMetadata = nil
}

func mergedImageMetadata(current, changes map[string]string) map[string]string {
	merged := copyMetadata(current)
	maps.Copy(merged, changes)
	return merged
}

// GetImageMetadata reads image metadata independently of detail faults.
func (s *Service) GetImageMetadata(projectID, volumeID string) (map[string]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return nil, ErrVolumeNotFound
	}
	if len(volume.ImageMetadata) == 0 {
		return nil, ErrVolumeImageMetadataNotFound
	}
	return maps.Clone(volume.ImageMetadata), nil
}

// SetImageMetadata adds or overwrites image metadata keys and returns them all.
func (s *Service) SetImageMetadata(
	projectID, volumeID string, metadata map[string]string,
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
	volume.ImageMetadata = mergedImageMetadata(volume.ImageMetadata, metadata)
	s.volumes[volumeID] = volume
	return maps.Clone(volume.ImageMetadata), nil
}

// DeleteImageMetadataKey removes one image metadata key.
func (s *Service) DeleteImageMetadataKey(projectID, volumeID, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if _, found := volume.ImageMetadata[key]; !found {
		return ErrVolumeImageMetadataNotFound
	}
	if err := checkMetadataWritable("Deleting", volume.State); err != nil {
		return err
	}
	volume.ImageMetadata = maps.Clone(volume.ImageMetadata)
	delete(volume.ImageMetadata, key)
	s.volumes[volumeID] = volume
	return nil
}

func checkMetadataWritable(operation string, state domain.State) error {
	if state != stateMaintenance && state != stateUploading {
		return nil
	}
	return stateError(operation + " volume metadata is not allowed for volumes in " + string(state) + " status.")
}
