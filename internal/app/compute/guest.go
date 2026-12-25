package compute

import (
	"fmt"
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const taskUpdatingPassword = "updating_password"

var powerStateNames = map[int]string{
	domain.PowerNoState: "pending", domain.PowerRunning: "running", domain.PowerPaused: "paused",
	domain.PowerShutdown: "shutdown",
}

// UnqualifiedStateError is a state refusal for which Nova names no attribute
// value, such as a server that never started.
type UnqualifiedStateError struct {
	ServerID string
}

func (e *UnqualifiedStateError) Error() string {
	return fmt.Sprintf("Instance %s is in an invalid state", e.ServerID)
}

// ChangeAdminPassword records Nova's changePassword action. The password is
// not stored.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5109-L5126
func (s *Service) ChangeAdminPassword(request ActionRequest, serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	if err := checkInstanceState(domain.ActionChangePassword, *server, domain.StatusActive); err != nil {
		return err
	}
	if server.LaunchedAt.IsZero() {
		return &UnqualifiedStateError{ServerID: serverID}
	}
	var refusal error
	effect := func() error {
		if record.guestGone {
			refusal = s.failPasswordWithoutGuest(record, request)
			return nil
		}
		server.UpdatedAt = s.now().UTC()
		s.recordAction(record, request, domain.ActionChangePassword)
		return nil
	}
	if !server.Placed {
		_ = effect()
		server.TaskState = taskUpdatingPassword
		return ErrServerWithoutHost
	}
	if err := s.perform(record, request, domain.ActionChangePassword, taskUpdatingPassword, effect, nil); err != nil {
		return err
	}
	return refusal
}

// CheckDiagnostics reports whether Nova can read the server's diagnostics. The
// compute host records its refusal as a fault of the server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L192-L216
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L7117-L7147
func (s *Service) CheckDiagnostics(projectID, serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if !record.server.Placed {
		return &NotReadyError{ServerID: serverID}
	}
	if _, power, _ := ServerStates(record.server); power != domain.PowerRunning || record.guestGone {
		s.recordFault(record, domain.Fault{Code: http.StatusBadRequest, Message: fmt.Sprintf(
			"Instance %s in power state %s. Cannot get_diagnostics while the instance is in this state.",
			serverID, powerStateNames[power],
		)})
		return &InvalidStateError{Message: fmt.Sprintf(
			"Cannot 'get_diagnostics' instance %s while it is in power state %s", serverID, powerStateNames[power])}
	}
	return nil
}

// CheckServer reports whether the project holds the server.
func (s *Service) CheckServer(projectID, serverID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.find(projectID, serverID); !ok {
		return ErrServerNotFound
	}
	return nil
}
