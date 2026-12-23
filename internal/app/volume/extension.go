package volume

import (
	"errors"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrInvalidExtensionSize = errors.New("new volume size must be larger than the current size")

type ExtensionSizeError struct {
	Current   int
	Requested int
}

func (e ExtensionSizeError) Error() string {
	return ErrInvalidExtensionSize.Error()
}

func (e ExtensionSizeError) Is(target error) bool {
	return target == ErrInvalidExtensionSize
}

type ExtensionStateError struct {
	State domain.State
}

func (e ExtensionStateError) Error() string {
	return "volume status " + string(e.State) + " does not permit extension"
}

func (e ExtensionStateError) Is(target error) bool {
	return target == ErrVolumeStateConflict
}

// StartExtension records the requested size of an available volume without
// changing the current size.
func (s *Service) StartExtension(projectID, volumeID string, newSize int, requestID ...string) error {
	return s.startExtension(TypeViewer{ProjectID: projectID}, projectID, volumeID, newSize, false, requestID)
}

// StartInUseExtension is StartExtension that also accepts in-use volumes,
// which return to in-use when the extension succeeds.
func (s *Service) StartInUseExtension(projectID, volumeID string, newSize int, requestID ...string) error {
	return s.startExtension(TypeViewer{ProjectID: projectID}, projectID, volumeID, newSize, true, requestID)
}

// StartExtensionFor extends another project's volume, keeping the requester's
// per-volume limit.
func (s *Service) StartExtensionFor(
	requester TypeViewer, projectID, volumeID string, newSize int, allowInUse bool, requestID ...string,
) error {
	return s.startExtension(requester, projectID, volumeID, newSize, allowInUse, requestID)
}

func (s *Service) startExtension(
	requester TypeViewer, projectID, volumeID string, newSize int, allowInUse bool, requestID []string,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if newSize <= 0 || newSize <= volume.Size {
		return ExtensionSizeError{Current: volume.Size, Requested: newSize}
	}
	if err := s.checkTypeSizeLocked(volume.TypeID, newSize); err != nil {
		return err
	}
	if volume.State != domain.StateAvailable && !(allowInUse && volume.State == domain.StateInUse) {
		return ExtensionStateError{State: volume.State}
	}
	if err := s.checkExtendQuotaLocked(requester, volume, newSize); err != nil {
		return err
	}
	switch s.scheduleFailureLocked(volume.TypeID, newSize-volume.Size) {
	case messageNoBackend:
		s.updateState(volume, volume.State)
		origin := messageOrigin{requester.ProjectID, strings.Join(requestID, "")}
		s.recordMessageLocked(origin, messageVolumeResource, volumeID, messageExtendAction, messageNoBackend)
	case messageUnknownError:
		s.updateState(volume, domain.StateExtending)
	default:
		s.updateState(volume, domain.StateExtending)
		s.extensions[volumeID] = newSize
		s.origins[volumeID] = messageOrigin{requester.ProjectID, strings.Join(requestID, "")}
		if s.completesOperations {
			return s.finishExtensionLocked(volumeID, false)
		}
	}
	return nil
}

// FinishExtension applies one outcome to a pending extension.
func (s *Service) FinishExtension(volumeID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finishExtensionLocked(volumeID, failed)
}

func (s *Service) finishExtensionLocked(volumeID string, failed bool) error {
	volume, ok := s.volumes[volumeID]
	if !ok {
		return ErrVolumeNotFound
	}
	newSize, pending := s.extensions[volumeID]
	if !pending || volume.State != domain.StateExtending {
		return ErrVolumeStateConflict
	}
	state := domain.StateErrorExtending
	if !failed {
		state = settledState(volume)
		volume.Size = newSize
	}
	s.updateState(volume, state)
	if failed {
		s.recordFailureLocked(volumeID, volume.ProjectID, messageVolumeResource, volumeID,
			messageExtendAction, messageExtendFailed)
	}
	delete(s.origins, volumeID)
	delete(s.extensions, volumeID)
	return nil
}

func settledState(volume domain.Volume) domain.State {
	if volume.Attached() {
		return domain.StateInUse
	}
	return domain.StateAvailable
}

var (
	ErrVolumeNotExtending           = errors.New("Volume is not being extended.")
	ErrExtensionAdminMetadataAbsent = errors.New("Required volume admin metadata is malformed or missing.")
)

// CheckExtensionCompletion reports why an extension completion request is
// refused.
func (s *Service) CheckExtensionCompletion(projectID, volumeID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	switch {
	case !ok:
		return ErrVolumeNotFound
	case volume.State != domain.StateExtending:
		return ErrVolumeNotExtending
	}
	return ErrExtensionAdminMetadataAbsent
}
