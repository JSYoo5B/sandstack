package baremetal

import (
	"fmt"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

// The kinds of conductor work.
const (
	operationVerify   = "verify"
	operationInspect  = "inspect"
	operationClean    = "clean"
	operationDeploy   = "deploy"
	operationDelete   = "delete"
	operationAdopt    = "adopt"
	operationRescue   = "rescue"
	operationUnrescue = "unrescue"
	operationService  = "service"
)

// SetHoldOperations decides whether new operations wait for a control instead
// of finishing at once.
func (s *Service) SetHoldOperations(hold bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold = hold
}

// begin starts conductor work on a node that has already entered the state of
// the operation. A held operation keeps the node locked, as a busy conductor
// does.
func (s *Service) begin(node *domain.Node, operation domain.Operation) {
	node.PendingOperation = &operation
	node.LastError = ""
	s.recordFlowStart(node)
	if !s.hold {
		s.finish(node)
		return
	}
	node.Reservation = ConductorHost
	if len(operation.Steps) > 0 {
		switch operation.Kind {
		case operationClean:
			node.CleanStep = domain.CloneDocument(operation.Steps[0])
			node.Internal["clean_steps"] = stepValues(operation.Steps)
		case operationService:
			node.ServiceStep = domain.CloneDocument(operation.Steps[0])
			node.Internal["service_steps"] = stepValues(operation.Steps)
		}
	}
	if operation.Kind == operationDeploy {
		node.DeployStep = domain.CloneDocument(fakeDeployStep)
	}
}

func stepValues(steps []map[string]any) []any {
	values := make([]any, len(steps))
	for i, step := range steps {
		values[i] = domain.CloneDocument(step)
	}
	return values
}

// release ends the work on a node and drops its lock.
func (s *Service) release(node *domain.Node) {
	node.PendingOperation, node.Reservation = nil, ""
	node.CleanStep, node.DeployStep, node.ServiceStep = nil, nil, nil
	for _, key := range []string{"clean_steps", "service_steps", "user_deploy_steps"} {
		delete(node.Internal, key)
	}
	s.touch(node)
}

// finish completes the pending operation as the fake interfaces do.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/drivers/modules/fake.py
func (s *Service) finish(node *domain.Node) {
	operation := *node.PendingOperation
	manual := node.TargetProvisionState == domain.StateManageable
	if operation.Kind == operationClean {
		if node.CleanStep["abort_after"] == true {
			s.abortClean(node, "fail")
			return
		}
		if _, problem := supportedSteps("clean", operation.Steps); problem != "" {
			node.CleanStep = nil
			s.failWith(node, fmt.Sprintf("Cannot clean node %s: %s", node.UUID, problem))
			return
		}
	}
	if operation.Kind == operationService {
		if node.ServiceStep["abort_after"] == true {
			s.stop(node, "fail", "", "By request, the service operation was aborted"+afterStep(node.ServiceStep))
			return
		}
		if _, problem := supportedSteps("service", operation.Steps); problem != "" {
			node.ServiceStep = nil
			s.failWith(node, fmt.Sprintf("Cannot service node %s: %s", node.UUID, problem))
			return
		}
	}
	event := "done"
	switch operation.Kind {
	case operationDelete:
		s.clearInstance(node)
		s.release(node)
		node.Fire("clean", "", s.now())
		s.startClean(node, nil)
		return
	case operationClean:
		if manual || node.Retired {
			event = "manage"
		}
	case operationDeploy:
		if len(operation.Steps) > 0 {
			s.failWith(node, "No deploy steps returned by the driver")
			return
		}
	}
	s.recordFlowEnd(node, "")
	if !node.Accepts(event) {
		node.Fire("resume", node.TargetProvisionState, s.now())
	}
	node.Fire(event, "", s.now())
	s.release(node)
}

// startClean runs a clean. A node that turned automated cleaning off skips it.
func (s *Service) startClean(node *domain.Node, steps []map[string]any) {
	if steps == nil && node.AutomatedClean != nil && !*node.AutomatedClean {
		node.PendingOperation = &domain.Operation{Kind: operationClean}
		node.Fire("done", "", s.now())
		s.release(node)
		return
	}
	s.begin(node, domain.Operation{Kind: operationClean, Steps: steps})
}

// clearInstance removes what an instance left on the node.
func (s *Service) clearInstance(node *domain.Node) {
	node.InstanceInfo, node.InstanceUUID, node.InstanceName = nil, nil, nil
	if node.Internal["automatic_lessee"] == true {
		node.Lessee = nil
		delete(node.Internal, "automatic_lessee")
	}
	delete(s.allocations, node.AllocationID)
	node.AllocationID = ""
}

// failWith sets the node aside with an error. Cleaning and servicing also put
// the node into maintenance when a step was running.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/utils.py
func (s *Service) failWith(node *domain.Node, message string) {
	target := ""
	s.record(node, operationEvents[node.PendingOperation.Kind], message, true)
	switch kind := node.PendingOperation.Kind; kind {
	case operationClean, operationService:
		step, fault := node.CleanStep, "clean failure"
		if kind == operationService {
			step, fault = node.ServiceStep, "service failure"
		}
		if len(step) > 0 {
			node.Maintenance, node.Fault = true, fault
			if !hasText(node.MaintenanceReason) {
				node.MaintenanceReason = &message
			}
		}
		if node.TargetProvisionState == domain.StateManageable {
			target = domain.StateManageable
		}
	case operationRescue:
		removeRescuePassword(node)
	case operationAdopt:
		node.PowerState = ""
	case operationDelete:
		s.clearInstance(node)
	}
	s.release(node)
	node.LastError = message
	node.Fire("fail", target, s.now())
}

// fail words a failure as the conductor does for the operation.
func (s *Service) fail(node *domain.Node, reason string) {
	formats := map[string]string{
		operationVerify:   "Failed to get power state for node " + escapePercent(node.UUID) + ". Error: %s",
		operationInspect:  "%s",
		operationClean:    "Failed to tear down from cleaning for node " + node.UUID + ", reason: %s",
		operationDeploy:   "Deploy step deploy.deploy failed: %s.",
		operationDelete:   "Failed to tear down: %s",
		operationAdopt:    "Error while attempting to adopt node " + node.UUID + ": %s.",
		operationRescue:   "Failed to rescue: %s",
		operationUnrescue: "Failed to unrescue: %s",
		operationService:  "Failed to tear down from service for node " + node.UUID + ", reason: %s",
	}
	format := formats[node.PendingOperation.Kind]
	for _, step := range []map[string]any{node.CleanStep, node.ServiceStep} {
		if len(step) > 0 {
			format = "Node " + node.UUID + " failed step " + escapePercent(stepID(step)) + ": %s"
			s.recordFlowEnd(node, pythonString(step["step"]))
		}
	}
	if node.PendingOperation.Kind == operationDeploy {
		s.recordFlowEnd(node, "deploy")
	}
	s.failWith(node, fmt.Sprintf(format, reason))
}

func removeRescuePassword(node *domain.Node) {
	delete(node.InstanceInfo, "rescue_password")
	delete(node.InstanceInfo, "hashed_rescue_password")
}

// FinishOperation completes or fails what a control held on a node.
func (s *Service) FinishOperation(uuid string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node := s.nodes[uuid]
	if node == nil {
		return nodeNotFound(uuid)
	}
	const reason = "SandStack was told to fail the operation"
	if node.PendingPowerOperation {
		s.finishPower(node, failed, reason)
		return nil
	}
	if node.PendingOperation == nil || heldAtStep(node) {
		return ErrOperationNotPending
	}
	if failed {
		s.fail(node, reason)
	} else {
		s.finish(node)
	}
	return nil
}

func heldAtStep(node *domain.Node) bool {
	return slices.Contains([]string{
		domain.StateDeployHold, domain.StateCleanHold, domain.StateServiceHold,
	}, node.ProvisionState)
}

// SuspendOperation moves held work to the state in which the conductor waits
// for the ramdisk, or to the one in which it waits for an unhold request.
func (s *Service) SuspendOperation(uuid string, untilUnheld bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node := s.nodes[uuid]
	if node == nil {
		return nodeNotFound(uuid)
	}
	event := "wait"
	if untilUnheld {
		event = "hold"
	}
	// A power change can hold the lock of a node whose own work already waits.
	if node.PendingPowerOperation || node.PendingOperation == nil || node.Reservation == "" ||
		!node.Fire(event, node.TargetProvisionState, s.now()) {
		return ErrOperationNotPending
	}
	node.Reservation = ""
	s.touch(node)
	return nil
}
