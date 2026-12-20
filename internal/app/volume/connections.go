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

func (s *Service) TerminateConnection(projectID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if attachment := volume.Attachment; attachment.ID != "" && !attachment.Legacy && !attachment.Managed {
		return ComputeAttachmentError{ServerID: attachment.ServerID}
	}
	if volume.State != domain.StateAttaching {
		return nil
	}
	state := domain.StateAvailable
	if volume.Attachment.ID != "" {
		state = domain.StateInUse
	}
	s.updateState(volume, state)
	return nil
}
