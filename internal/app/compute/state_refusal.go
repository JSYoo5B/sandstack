package compute

import (
	"fmt"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

type stateRefusal struct {
	message  string
	sentinel error
}

func (e *stateRefusal) Error() string { return e.message }

func (e *stateRefusal) Unwrap() error { return e.sentinel }

// checkServerState applies a check_instance_state that accepts any task state.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L141-L185
func checkServerState(sentinel error, method string, server domain.Server, allowed []domain.Status) error {
	if status := server.Status(); !slices.Contains(allowed, status) {
		return &stateRefusal{sentinel: sentinel, message: fmt.Sprintf(
			"Cannot '%s' instance %s while it is in vm_state %s", method, server.ID, vmState(status))}
	}
	if server.LaunchedAt.IsZero() {
		return &UnqualifiedStateError{ServerID: server.ID}
	}
	return nil
}

// checkIdleServerState applies a check_instance_state that also refuses a
// server with a task in progress.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L141-L185
func checkIdleServerState(sentinel error, method string, server domain.Server, allowed []domain.Status) error {
	if slices.Contains(allowed, server.Status()) && server.TaskState != "" {
		return &stateRefusal{sentinel: sentinel, message: fmt.Sprintf(
			"Cannot '%s' instance %s while it is in task_state %s", method, server.ID, server.TaskState)}
	}
	return checkServerState(sentinel, method, server, allowed)
}
