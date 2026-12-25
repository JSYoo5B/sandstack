package volume

import (
	"errors"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// attachedServers receives volume events after the volume lock is released,
// because Compute calls Block Storage while it holds its own lock.
type attachedServers interface {
	VolumeExtended(volumeID string, serverIDs []string)
	// SwapMigratedVolume reports whether every server took the destination volume.
	SwapMigratedVolume(volume domain.Volume, luks bool) bool
}

func (s *Service) WithAttachedServers(servers attachedServers) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.servers = servers
	return s
}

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

func (s *Service) StartExtensionFor(
	requester TypeViewer, projectID, volumeID string, newSize int, allowInUse bool, requestID ...string,
) error {
	return s.startExtension(requester, projectID, volumeID, newSize, allowInUse, requestID)
}

func (s *Service) startExtension(
	requester TypeViewer, projectID, volumeID string, newSize int, allowInUse bool, requestID []string,
) error {
	s.mu.Lock()
	serverIDs, err := s.startExtensionLocked(requester, projectID, volumeID, newSize, allowInUse, requestID)
	s.mu.Unlock()
	s.reportExtension(volumeID, serverIDs)
	return err
}

func (s *Service) startExtensionLocked(
	requester TypeViewer, projectID, volumeID string, newSize int, allowInUse bool, requestID []string,
) ([]string, error) {
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return nil, ErrVolumeNotFound
	}
	if newSize <= 0 || newSize <= volume.Size {
		return nil, ExtensionSizeError{Current: volume.Size, Requested: newSize}
	}
	if err := s.checkTypeSizeLocked(volume.TypeID, newSize); err != nil {
		return nil, err
	}
	if volume.State != domain.StateAvailable && !(allowInUse && volume.State == domain.StateInUse) {
		return nil, ExtensionStateError{State: volume.State}
	}
	if err := s.checkExtendQuotaLocked(requester, volume, newSize); err != nil {
		return nil, err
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
	return nil, nil
}

// FinishExtension applies one outcome to a pending extension.
func (s *Service) FinishExtension(volumeID string, failed bool) error {
	s.mu.Lock()
	serverIDs, err := s.finishExtensionLocked(volumeID, failed)
	s.mu.Unlock()
	s.reportExtension(volumeID, serverIDs)
	return err
}

func (s *Service) reportExtension(volumeID string, serverIDs []string) {
	if s.servers != nil && len(serverIDs) > 0 {
		s.servers.VolumeExtended(volumeID, serverIDs)
	}
}

// finishExtensionLocked returns the servers to notify of a larger volume. It
// overwrites a status that an administrator set meanwhile.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3036-L3061
func (s *Service) finishExtensionLocked(volumeID string, failed bool) ([]string, error) {
	volume, ok := s.volumes[volumeID]
	if !ok {
		return nil, ErrVolumeNotFound
	}
	newSize, pending := s.extensions[volumeID]
	if !pending {
		return nil, ErrVolumeStateConflict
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
	if failed {
		return nil, nil
	}
	var serverIDs []string
	for _, attachment := range volume.Attachments {
		if attachment.ServerID != "" {
			serverIDs = append(serverIDs, attachment.ServerID)
		}
	}
	return serverIDs, nil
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
