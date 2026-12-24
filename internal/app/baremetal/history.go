package baremetal

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

// operationEvents are the event types under which the conductor records the
// failure of an operation.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/states.py
var operationEvents = map[string]string{
	operationVerify: "verify", operationInspect: "introspection", operationClean: domain.StateCleaning,
	operationDeploy: domain.StateDeploying, operationDelete: "unprovision", operationAdopt: "adoption",
	operationRescue: domain.StateRescue, operationUnrescue: domain.StateRescue,
	operationService: domain.StateServicing,
}

var fakeDeployStep = map[string]any{
	"interface": "deploy", "step": "deploy", "priority": 100, "abortable": true, "argsinfo": nil,
}

// record adds to the history of a node in the state that it has at the moment.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/utils.py
func (s *Service) record(node *domain.Node, kind, message string, failed bool) {
	s.recordFor(node.OperationUserID, node, kind, message, failed)
}

// recordFor names the user of work that can run beside the pending operation.
func (s *Service) recordFor(userID string, node *domain.Node, kind, message string, failed bool) {
	event := domain.Event{
		ID: s.nextID(), UUID: s.newUUID(), CreatedAt: s.now(), Failed: failed, Type: kind, Message: message,
		UserID: userID, ProvisionState: node.ProvisionState,
		TargetProvisionState: node.TargetProvisionState,
	}
	if node.ProvisionUpdatedAt != nil {
		seconds := int(event.CreatedAt.Sub(*node.ProvisionUpdatedAt).Seconds())
		event.Seconds = &seconds
	}
	s.history[node.UUID] = append(s.history[node.UUID], event)
}

// stepFlow names the work that runs steps, and is empty for other work.
func stepFlow(node *domain.Node) string {
	switch node.PendingOperation.Kind {
	case operationClean:
		if node.TargetProvisionState == domain.StateManageable {
			return "manual_cleaning"
		}
		return "automated_cleaning"
	case operationDeploy:
		return "deployment"
	case operationService:
		return "servicing"
	default:
		return ""
	}
}

// flowSteps are the steps of the pending operation as the conductor has
// composed them, with their secrets masked. Steps that cannot be composed end
// the work before it starts, except that servicing asks the ramdisk again.
func flowSteps(node *domain.Node) (steps []any, composed bool) {
	operation := node.PendingOperation
	requested := make([]map[string]any, len(operation.Steps))
	for i, step := range operation.Steps {
		requested[i] = domain.CloneDocument(step)
	}
	switch operation.Kind {
	case operationDeploy:
		return []any{fakeDeployStep}, len(requested) == 0
	case operationClean, operationService:
		supported, problem := supportedSteps(operation.Kind, domain.Operation{
			Steps: requested, DisableRamdisk: operation.DisableRamdisk,
		})
		if problem == "" {
			requested = supported
		} else if operation.Kind == operationClean {
			return nil, false
		}
	}
	steps = make([]any, len(requested))
	for i, step := range requested {
		steps[i] = maskDocument(step)
	}
	return steps, true
}

func (s *Service) recordFlowStart(node *domain.Node) {
	flow := stepFlow(node)
	steps, composed := flowSteps(node)
	if flow == "" || !composed {
		return
	}
	s.record(node, flow+"_start", "Starting "+strings.ReplaceAll(flow, "_", " ")+" with steps="+Repr(steps), false)
}

// recordFlowEnd records that the steps ended, at the named one if it failed.
// Ironic forgets the steps of a clean or a service before it records success.
func (s *Service) recordFlowEnd(node *domain.Node, failedStep string) {
	flow := stepFlow(node)
	if flow == "" {
		return
	}
	title := map[string]string{
		"manual_cleaning": "Manual Cleaning", "automated_cleaning": "Automated Cleaning",
		"deployment": "Deployment", "servicing": "Servicing",
	}[flow]
	steps, _ := flowSteps(node)
	if failedStep != "" {
		s.record(node, flow+"_end", title+" aborted at step '"+failedStep+"' with steps="+Repr(steps), true)
		return
	}
	if node.PendingOperation.Kind != operationDeploy {
		steps = nil
	}
	s.record(node, flow+"_end", title+" completed successfully with steps="+Repr(steps), false)
}

// EventAttributes are the fields of a history record.
func EventAttributes(event domain.Event) map[string]any {
	attributes := map[string]any{
		"id": event.ID, "uuid": event.UUID, "created_at": timeText(&event.CreatedAt), "severity": "INFO",
		"event": event.Message, "event_type": event.Type, "conductor": ConductorHost,
		"user": orNull(event.UserID), "project": nil, "state": orNull(event.ProvisionState),
		"target_provision_state": orNull(event.TargetProvisionState), "duration_seconds": nil,
	}
	if event.Failed {
		attributes["severity"] = "ERROR"
	}
	if event.Seconds != nil {
		attributes["duration_seconds"] = *event.Seconds
	}
	return attributes
}

func eventNotFound(uuid string) error {
	return refuse(KindNotFound, "Node history record %s could not be found.", uuid)
}

// History lists the records of a node and returns the UUID of the node.
func (s *Service) History(caller Caller, ident string, page Page) (string, []domain.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:history:get")
	if err != nil {
		return "", nil, err
	}
	events := slices.Clone(s.history[node.UUID])
	if page.Marker != "" && !slices.ContainsFunc(events, func(event domain.Event) bool {
		return event.UUID == page.Marker
	}) {
		return "", nil, eventNotFound(page.Marker)
	}
	keys := []string{"updated_at"}
	for key := range EventAttributes(domain.Event{}) {
		keys = append(keys, key)
	}
	limit, err := page.validate(nil, keys)
	if err != nil {
		return "", nil, err
	}
	return node.UUID, paginate(events, page, limit,
		func(event domain.Event) string { return event.UUID },
		func(event domain.Event) any { return EventAttributes(event)[page.SortKey] }), nil
}

// HistoryEvent returns one record of a node and the UUID of the node.
func (s *Service) HistoryEvent(caller Caller, ident, uuid string) (string, domain.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:history:get")
	if err != nil {
		return "", domain.Event{}, err
	}
	for _, event := range s.history[node.UUID] {
		if event.UUID == uuid {
			return node.UUID, event, nil
		}
	}
	return "", domain.Event{}, eventNotFound(uuid)
}
