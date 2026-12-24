package volume

import (
	"errors"
	"fmt"
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrVolumeSourceNotFound = errors.New("source volume not found")
	ErrVolumeSourceState    = errors.New(
		"Invalid volume: Originating source volume status must be one of 'available, in-use' values")
	ErrVolumeSmallerThanSource = errors.New("volume size is smaller than the source volume")
)

type VolumeSmallerThanSourceError struct {
	Size       int
	SourceSize int
}

func (e VolumeSmallerThanSourceError) Error() string {
	return fmt.Sprintf("Invalid input received: Volume size '%d'GB cannot be smaller than original volume size  %dGB. "+
		"They must be >= original volume size.", e.Size, e.SourceSize)
}

func (e VolumeSmallerThanSourceError) Is(target error) bool {
	return target == ErrVolumeSmallerThanSource
}

// CreateFromVolume accepts an owned source and captures its volume provenance.
// A zero size inherits the source size.
func (s *Service) CreateFromVolume(
	projectID, userID, sourceVolumeID, name, description string,
	size int,
	metadata map[string]string,
) (domain.Volume, error) {
	return s.createFromVolume(owner{projectID: projectID, userID: userID}, "", sourceVolumeID, name, description, size, metadata)
}

func (s *Service) createFromVolume(
	creator owner, typeID, sourceVolumeID, name, description string,
	size int,
	metadata map[string]string,
) (domain.Volume, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	source, ok := s.readableVolume(creator.projectID, creator.admin, sourceVolumeID)
	if !ok || sourceVolumeID == "" {
		return domain.Volume{}, ErrVolumeSourceNotFound
	}
	if err := s.checkSourceEncryption(typeID, source.TypeID, true); err != nil {
		return domain.Volume{}, err
	}
	if source.State != domain.StateAvailable && source.State != domain.StateInUse {
		return domain.Volume{}, ErrVolumeSourceState
	}
	if size == 0 {
		size = source.Size
	}
	if size <= 0 {
		return domain.Volume{}, ErrInvalidVolumeSize
	}
	if size < source.Size {
		return domain.Volume{}, VolumeSmallerThanSourceError{Size: size, SourceSize: source.Size}
	}
	if typeID == "" {
		typeID = source.TypeID
	}
	provenance := volumeSource{volumeID: source.ID, bootable: source.Bootable, typeID: typeID}
	if source.Bootable {
		provenance.imageMetadata = maps.Clone(source.ImageMetadata)
	}
	return s.acceptCreationLocked(s.createVolume(creator, name, description, size, metadata, provenance))
}
