package compute

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var ErrServerPowerState = errors.New("the server cannot perform this action in its current state")

// PowerStateError carries Nova's conflict message for a rejected transition.
type PowerStateError struct {
	Message string
}

func (e *PowerStateError) Error() string { return e.Message }

func (e *PowerStateError) Unwrap() error { return ErrServerPowerState }

var hardRebootStates = []domain.Status{
	domain.StatusActive, domain.StatusShutoff, domain.StatusPaused, domain.StatusSuspended, domain.StatusError,
}

func (s *Service) SetPower(request ActionRequest, serverID string, powered bool) error {
	if powered {
		return s.transition(request, serverID, domain.ActionStart, domain.StatusActive, s.startShares,
			domain.StatusShutoff)
	}
	return s.transition(request, serverID, domain.ActionStop, domain.StatusShutoff, s.stopShares,
		domain.StatusActive, domain.StatusError)
}

func (s *Service) Reboot(request ActionRequest, serverID string, hard bool) error {
	if hard {
		return s.transition(request, serverID, domain.ActionReboot, domain.StatusActive, s.hardRebootShares,
			hardRebootStates...)
	}
	return s.transition(request, serverID, domain.ActionReboot, domain.StatusActive, s.softRebootShares,
		domain.StatusActive)
}

func (s *Service) Pause(request ActionRequest, serverID string) error {
	return s.transition(request, serverID, domain.ActionPause, domain.StatusPaused, nil, domain.StatusActive)
}

func (s *Service) Unpause(request ActionRequest, serverID string) error {
	return s.transition(request, serverID, domain.ActionUnpause, domain.StatusActive, nil, domain.StatusPaused)
}

func (s *Service) Suspend(request ActionRequest, serverID string) error {
	return s.transition(request, serverID, domain.ActionSuspend, domain.StatusSuspended, nil, domain.StatusActive)
}

func (s *Service) Resume(request ActionRequest, serverID string) error {
	return s.transition(request, serverID, domain.ActionResume, domain.StatusActive, nil, domain.StatusSuspended)
}

func (s *Service) transition(
	request ActionRequest, serverID, action string, target domain.Status,
	settle func(record *serverRecord, previous domain.Status), allowed ...domain.Status,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if action == domain.ActionSuspend {
		if err := record.refuseShares(); err != nil {
			return err
		}
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	needsHost := action == domain.ActionStart || action == domain.ActionStop
	if needsHost && lacksHost(*server) {
		return &NotReadyError{ServerID: serverID}
	}
	if err := checkInstanceState(action, *server, allowed...); err != nil {
		return &PowerStateError{Message: err.Error()}
	}
	if server.LaunchedAt.IsZero() {
		return &UnqualifiedStateError{ServerID: serverID}
	}
	previous := server.Status()
	server.State = target
	server.ClearFault()
	server.UpdatedAt = s.now().UTC()
	s.recordAction(record, request, action)
	if settle != nil {
		settle(record, previous)
	}
	return nil
}

func lacksHost(server domain.Server) bool {
	hostless := server.LaunchedAt.IsZero() || server.Status() == domain.StatusShelvedOffloaded
	return hostless && !server.Placed && server.Status() != domain.StatusBuild
}
