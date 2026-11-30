package volume

import (
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const ReadOnlyAdminMetadataKey = "readonly"

type ReadOnlyStateError struct {
	VolumeID string
	State    domain.State
}

func (e ReadOnlyStateError) Error() string {
	return "Volume " + e.VolumeID + " status must be available to update readonly flag, but current status is: " +
		string(e.State) + "."
}

func (e ReadOnlyStateError) Is(target error) bool {
	return target == ErrVolumeStateConflict
}

func (s *Service) SetReadOnly(projectID, volumeID string, readOnly bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if volume.State != domain.StateAvailable {
		return ReadOnlyStateError{VolumeID: volume.ID, State: volume.State}
	}
	adminMetadata := maps.Clone(volume.AdminMetadata)
	if adminMetadata == nil {
		adminMetadata = map[string]string{}
	}
	adminMetadata[ReadOnlyAdminMetadataKey] = "False"
	if readOnly {
		adminMetadata[ReadOnlyAdminMetadataKey] = "True"
	}
	volume.AdminMetadata = adminMetadata
	s.volumes[volumeID] = volume
	return nil
}
