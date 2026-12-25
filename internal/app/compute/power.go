package compute

import (
	"errors"
	"slices"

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
		return s.transition(request, serverID, domain.ActionStart, taskPoweringOn, domain.StatusActive, s.startShares,
			domain.StatusShutoff)
	}
	return s.transition(request, serverID, domain.ActionStop, taskPoweringOff, domain.StatusShutoff, s.stopShares,
		domain.StatusActive, domain.StatusError)
}

func (s *Service) Reboot(request ActionRequest, serverID string, hard bool) error {
	if hard {
		return s.transition(request, serverID, domain.ActionReboot, taskRebootingHard, domain.StatusActive,
			s.hardRebootShares, hardRebootStates...)
	}
	return s.transition(request, serverID, domain.ActionReboot, taskRebooting, domain.StatusActive,
		s.softRebootShares, domain.StatusActive)
}

func (s *Service) Pause(request ActionRequest, serverID string) error {
	return s.transition(request, serverID, domain.ActionPause, taskPausing, domain.StatusPaused, nil,
		domain.StatusActive)
}

func (s *Service) Unpause(request ActionRequest, serverID string) error {
	return s.transition(request, serverID, domain.ActionUnpause, taskUnpausing, domain.StatusActive, nil,
		domain.StatusPaused)
}

func (s *Service) Suspend(request ActionRequest, serverID string) error {
	return s.transition(request, serverID, domain.ActionSuspend, taskSuspending, domain.StatusSuspended, nil,
		domain.StatusActive)
}

func (s *Service) Resume(request ActionRequest, serverID string) error {
	return s.transition(request, serverID, domain.ActionResume, taskResuming, domain.StatusActive, nil,
		domain.StatusSuspended)
}

func (s *Service) transition(
	request ActionRequest, serverID, action, taskState string, target domain.Status,
	settle func(record *serverRecord, previous domain.Server), allowed ...domain.Status,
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
		if err := refuseAccelerators(record.server.Flavor); err != nil {
			return err
		}
		if err := record.refuseMemoryEncryption("suspend"); err != nil {
			return err
		}
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	needsHost := action == domain.ActionStart || action == domain.ActionStop
	if needsHost && !server.Placed {
		return &NotReadyError{ServerID: serverID}
	}
	checked := *server
	if taskState == taskRebootingHard && slices.Contains(hardRebootTasks, checked.TaskState) {
		checked.TaskState = ""
	}
	if err := checkInstanceState(action, checked, allowed...); err != nil {
		return &PowerStateError{Message: err.Error()}
	}
	if server.LaunchedAt.IsZero() {
		return &UnqualifiedStateError{ServerID: serverID}
	}
	record.abandonHeld()
	powersOn := action == domain.ActionStart || taskState == taskRebootingHard
	return s.perform(record, request, action, taskState, func() error {
		if action == domain.ActionReboot {
			s.dropStaleVolumes(record, request)
		}
		if record.guestGone && needsGuest(action, taskState) {
			s.failWithoutGuest(record, request, action)
			return nil
		}
		// A resume finds the domain that the suspend kept and leaves its ports alone.
		recreates := powersOn || (record.guestGone && action == domain.ActionResume)
		if recreates && s.failUnboundPowerOn(record, request, action) {
			return nil
		}
		if recreates {
			record.guestGone = false
		}
		previous := *server
		server.SetGuestState(target)
		server.ClearFault()
		server.UpdatedAt = s.now().UTC()
		s.recordAction(record, request, action)
		if settle != nil {
			settle(record, previous)
		}
		return nil
	}, nil)
}
