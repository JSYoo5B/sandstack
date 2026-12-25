package volume

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrConnectionInMaintenance = errors.New("The volume connection cannot be initialized in maintenance mode.")
	ErrConnectionOptions       = errors.New("The volume connection options cannot be parsed.")
)

func (s *Service) InitializeConnection(projectID, volumeID string, enforceMultipath any) (map[string]any, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	switch {
	case !ok:
		return nil, ErrVolumeNotFound
	case volume.State == domain.StateMaintenance:
		return nil, ErrConnectionInMaintenance
	}
	if enforceMultipath == nil {
		enforceMultipath = false
	}
	data, err := s.fakeConnectionInfo(volume, "", enforceMultipath)
	if err != nil {
		return nil, err
	}
	delete(data, "driver_volume_type")
	delete(data, "attachment_id")
	return map[string]any{
		"driver_volume_type": FakeDriverVolumeType,
		"data":               data,
		"enforce_multipath":  enforceMultipath,
	}, nil
}

func (s *Service) TerminateConnection(projectID, volumeID string, sources ...RequestSource) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if err := attachmentDeletionRefusal(volume, sources); err != nil {
		return err
	}
	if volume.State != domain.StateAttaching {
		return nil
	}
	s.updateState(volume, settledState(volume))
	return nil
}

func attachmentDeletionRefusal(volume domain.Volume, sources []RequestSource) error {
	switch {
	case fromService(sources):
		return nil
	case len(volume.Attachments) > 1:
		return ComputeAttachmentError{}
	case volume.Attached() && connectedToServer(volume.Attachments[0]):
		return ComputeAttachmentError{ServerID: volume.Attachments[0].ServerID}
	}
	return nil
}
