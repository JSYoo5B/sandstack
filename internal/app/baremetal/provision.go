package baremetal

import (
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

// ProvisionRequest is the body of a provision state change.
type ProvisionRequest struct {
	Target         string
	ConfigDrive    any
	CleanSteps     []any
	DeploySteps    []any
	ServiceSteps   []any
	RescuePassword *string
	DisableRamdisk *bool
	Runbook        string
}

// verbVersions are the microversions that introduced a provision target.
// "undeploy" is missing, since Ironic looks up its version as "delete".
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/utils.py
var verbVersions = map[string]int{
	"manage": 4, "provide": 4, "inspect": 6, "abort": 13, "clean": 15, "adopt": 17,
	"rescue": 38, "unrescue": 38, "deploy": 73, "unhold": 85, "service": 87,
}

func invalidState(action string, node *domain.Node, state string) error {
	return invalid(`The requested action "%s" can not be performed on node "%s" while it is in state "%s".`,
		action, node.UUID, state)
}

func inMaintenance(operation string, node *domain.Node) error {
	return invalid("The %s operation can't be performed on node %s because it's in maintenance mode.",
		operation, node.UUID)
}

// Provision asks for a provision state change, in the order in which the API
// and then the conductor check it.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (s *Service) Provision(caller Caller, ident string, request ProvisionRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:set_provision_state")
	if err != nil {
		return err
	}
	target := request.Target
	if caller.Minor < verbVersions[target] {
		return errNotAcceptable
	}
	if err := s.authorizeSteps(caller, node, request); err != nil {
		return err
	}
	if (target == "active" || target == "rebuild") && node.Maintenance {
		return inMaintenance("provisioning", node)
	}
	event, known := domain.EventForVerb(target)
	if !known || !node.Accepts(event) {
		if err := lock(node); err != nil {
			return err
		}
		return invalidState(target, node, node.ProvisionState)
	}
	if err := checkConfigDrive(caller, target, request.ConfigDrive); err != nil {
		return err
	}
	if request.Runbook != "" {
		if request, err = s.useRunbook(caller, node, request); err != nil {
			return err
		}
	}
	if err := checkProvisionOptions(caller, node, request); err != nil {
		return err
	}
	steps, err := s.checkRequestedSteps(caller, request)
	if err != nil {
		return err
	}
	if err := lock(node); err != nil {
		return err
	}
	node.OperationUserID = caller.Credentials.UserID
	return s.perform(node, event, request, steps)
}

func (s *Service) authorizeSteps(caller Caller, node *domain.Node, request ProvisionRequest) error {
	if request.Runbook != "" {
		return nil
	}
	target := ownership(node.Owner, node.Lessee)
	if len(request.CleanSteps) > 0 {
		if err := s.authorize(caller, "node:set_provision_state:clean_steps", target); err != nil {
			return err
		}
	}
	if len(request.ServiceSteps) > 0 {
		return s.authorize(caller, "node:set_provision_state:service_steps", target)
	}
	return nil
}

func checkProvisionOptions(caller Caller, node *domain.Node, request ProvisionRequest) error {
	target := request.Target
	if request.DisableRamdisk != nil {
		switch {
		case target != "clean" && target != "service":
			return invalid("disable_ramdisk is supported only with manual cleaning or servicing")
		case target == "clean" && caller.Minor < 70, target == "service" && caller.Minor < 108:
			return notAllowed("disable_ramdisk is not acceptable in this API version")
		}
	}
	if request.Runbook != "" && (len(request.CleanSteps) > 0 && target != "clean" ||
		len(request.ServiceSteps) > 0 && target != "service") {
		return invalid(`"runbooks" is only valid when setting target provision state to any of ['clean', 'service']`)
	}
	if len(request.CleanSteps) > 0 && target != "clean" {
		return invalid(`"clean_steps" is only valid when setting target provision state to clean`)
	}
	if len(request.DeploySteps) > 0 {
		if caller.Minor < 69 {
			return notAllowed("Request not acceptable. The minimal required API version should be 1.69")
		}
		if target != "active" && target != "rebuild" {
			return invalid(`"deploy_steps" is only valid when setting target provision state to active or rebuild`)
		}
	}
	if request.RescuePassword != nil && target != "rescue" {
		return invalid(`"rescue_password" is only valid when setting target provision state to rescue`)
	}
	if target == "abort" && (node.ProvisionState == domain.StateInspectWait && caller.Minor < 41 ||
		node.ProvisionState == domain.StateDeployWait && caller.Minor < 110) {
		return errNotAcceptable
	}
	if len(request.ServiceSteps) > 0 && target != "service" {
		return invalid(`"service_steps" is only valid when setting target provision state to service`)
	}
	return nil
}

// checkConfigDrive accepts a JSON document, a URL or base64 text. SandStack
// stores a URL without reading it.
func checkConfigDrive(caller Caller, target string, drive any) error {
	switch drive {
	case nil, "":
		return nil
	}
	allowed := "active"
	if caller.Minor >= 35 {
		allowed = "active, rebuild"
	}
	if target != "active" && (target != "rebuild" || caller.Minor < 35) {
		return invalid("Adding a config drive is only supported when setting provision state to %s", allowed)
	}
	if document, ok := drive.(map[string]any); ok {
		if len(document) == 0 {
			return nil
		}
		object := property{types: []string{"object"}}
		schema := objectSchema{properties: map[string]property{
			"meta_data": object, "network_data": object, "vendor_data": object,
			"user_data": {types: []string{"object", "array", "string", "null"}},
		}}
		if schema.refusal(document) != "" {
			return invalid("Invalid configdrive format: %s is not valid under any of the given schemas", Repr(document))
		}
		if caller.Minor < 56 {
			return invalid("Providing a JSON object for configdrive is only supported starting with API version 1.56")
		}
		if _, vendor := document["vendor_data"]; vendor && caller.Minor < 59 {
			return invalid("Providing vendor_data in configdrive is only supported starting with API version 1.59")
		}
		return nil
	}
	text, _ := drive.(string)
	const base64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=\n\r\t "
	if !strings.Contains(text, "://") && strings.Trim(text, base64) != "" {
		return invalid("Invalid configdrive format: it is neither a JSON, nor a URL, nor a base64 string")
	}
	return nil
}

func (s *Service) checkRequestedSteps(caller Caller, request ProvisionRequest) ([]map[string]any, error) {
	switch request.Target {
	case "active", "deploy", "rebuild":
		return s.checkSteps(caller, "deploy", request.DeploySteps, deployStepSchema)
	case "clean":
		if len(request.CleanSteps) == 0 {
			return nil, invalid(`"clean_steps" is required when setting target provision state to clean`)
		}
		return s.checkSteps(caller, "clean", request.CleanSteps, cleanStepSchema)
	case "service":
		if len(request.ServiceSteps) == 0 {
			return nil, invalid(`"service_steps" is required when setting target provision state to service`)
		}
		return s.checkSteps(caller, "service", request.ServiceSteps, serviceStepSchema)
	case "rescue":
		if request.RescuePassword == nil || strings.TrimSpace(*request.RescuePassword) == "" {
			return nil, invalid(`A non-empty "rescue_password" is required when setting target provision state to rescue`)
		}
	}
	return nil, nil
}

// perform is the conductor's part of a request.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/manager.py
func (s *Service) perform(
	node *domain.Node, event string, request ProvisionRequest, steps []map[string]any,
) error {
	now := s.now()
	disableRamdisk := request.DisableRamdisk != nil && *request.DisableRamdisk
	switch event {
	case "deploy", "rebuild":
		return s.deploy(node, event, request.ConfigDrive, steps)
	case "delete":
		if node.Protected {
			return protectedNode(node)
		}
		node.Fire(event, "", now)
		s.begin(node, domain.Operation{Kind: operationDelete})
	case "rescue", "unrescue":
		if node.Maintenance {
			return inMaintenance(strings.TrimSuffix(event, "e")+"ing", node)
		}
		if event == "unrescue" {
			node.Fire(event, "", now)
			s.begin(node, domain.Operation{Kind: operationUnrescue})
			return nil
		}
		if node.InstanceInfo == nil {
			node.InstanceInfo = map[string]any{}
		}
		// Every reader gets both masked, so no hash is computed.
		node.InstanceInfo["rescue_password"] = maskedSecret
		node.InstanceInfo["hashed_rescue_password"] = maskedSecret
		node.Fire(event, "", now)
		s.begin(node, domain.Operation{Kind: operationRescue})
	case "clean":
		if node.Maintenance {
			return inMaintenance("cleaning", node)
		}
		node.Fire(event, domain.StateManageable, now)
		s.begin(node, domain.Operation{Kind: operationClean, Steps: steps, DisableRamdisk: disableRamdisk})
	case "service":
		if node.Maintenance {
			return inMaintenance("service", node)
		}
		node.Fire(event, domain.StateActive, now)
		s.begin(node, domain.Operation{Kind: operationService, Steps: steps, DisableRamdisk: disableRamdisk})
	case "inspect":
		node.Fire(event, "", now)
		s.begin(node, domain.Operation{Kind: operationInspect})
	case "adopt":
		node.Fire(event, "", now)
		s.begin(node, domain.Operation{Kind: operationAdopt})
	case "provide":
		if node.Retired {
			return invalid("The providing operation can't be performed on node %s because it is retired.", node.UUID)
		}
		node.Fire(event, "", now)
		node.LastError = ""
		s.startClean(node, nil)
	case "manage":
		verifies := node.ProvisionState == domain.StateEnroll
		node.Fire(event, "", now)
		s.touch(node)
		if verifies {
			s.begin(node, domain.Operation{Kind: operationVerify})
		}
	case "abort":
		return s.abort(node)
	default:
		node.Fire(event, node.TargetProvisionState, now)
		s.touch(node)
	}
	return nil
}

func (s *Service) deploy(node *domain.Node, event string, drive any, steps []map[string]any) error {
	if node.Maintenance {
		return inMaintenance("provisioning", node)
	}
	if event == "rebuild" && node.Protected {
		return protectedNode(node)
	}
	if message := checkInstanceTraits(node); message != "" {
		return invalid("Failed to validate deploy or power info for node %s: %s", node.UUID, message)
	}
	disabled, err := checkDeploySteps(node, steps)
	if err != nil {
		return err
	}
	added, refusal := s.templateSteps(node)
	if refusal != "" {
		return invalid("Failed to validate deploy or power info for node %s: %s", node.UUID, refusal)
	}
	if !disabled && len(added) > 0 {
		disabled, steps = true, added
	}
	if event == "deploy" {
		if project, _ := node.InstanceInfo["project_id"].(string); project != "" && node.Lessee == nil {
			node.Lessee = &project
			node.Internal["automatic_lessee"] = true
		}
	}
	if drive != nil && drive != "" {
		if node.InstanceInfo == nil {
			node.InstanceInfo = map[string]any{}
		}
		node.InstanceInfo["configdrive"] = domain.CloneValue(drive)
	}
	node.Fire(event, "", s.now())
	operation := domain.Operation{Kind: operationDeploy}
	if disabled {
		operation.Steps = steps
	}
	s.begin(node, operation)
	return nil
}

// abort stops work that waits. A step that cannot be aborted ends first.
func (s *Service) abort(node *domain.Node) error {
	switch node.ProvisionState {
	case domain.StateCleanWait, domain.StateCleanHold:
		if len(node.CleanStep) > 0 && node.CleanStep["abortable"] != true {
			node.CleanStep["abort_after"] = true
			s.touch(node)
			return nil
		}
		s.abortClean(node, "abort")
	case domain.StateServiceWait, domain.StateServiceHold:
		if len(node.ServiceStep) > 0 && node.ServiceStep["abortable"] != true {
			node.ServiceStep["abort_after"] = true
			s.touch(node)
			return nil
		}
		s.abortService(node)
	case domain.StateServiceFailed:
		if node.Maintenance {
			return conflict(`Can not abort service on node "%s" while it is in maintenance mode. Please remove the `+
				"node from maintenance prior to issuing the request to abort the service operation.", node.UUID)
		}
		s.stop(node, "abort", "", "By request, the service operation was aborted")
	case domain.StateRescueWait:
		removeRescuePassword(node)
		s.stop(node, "abort", "", "")
		s.record(node, domain.StateRescue, "By request, the rescue operation was aborted.", false)
	case domain.StateInspectWait:
		return unsupported("abort")
	case domain.StateDeployWait:
		s.stop(node, "abort", "", "By request, the deploy operation was aborted"+afterStep(node.DeployStep))
	case domain.StateDeployHold:
		// The conductor tears the node down here but its state machine has no
		// way from "deploy failed" to "cleaning", so the node stays there.
		s.stop(node, "abort", "", "")
		s.clearInstance(node)
	}
	return nil
}

func (s *Service) stop(node *domain.Node, event, target, message string) {
	node.Fire(event, target, s.now())
	s.release(node)
	node.LastError = message
}

func (s *Service) abortClean(node *domain.Node, event string) {
	target := ""
	if node.TargetProvisionState == domain.StateManageable {
		target = domain.StateManageable
	}
	s.stop(node, event, target, "By request, the clean operation was aborted"+afterStep(node.CleanStep))
}

func (s *Service) abortService(node *domain.Node) {
	message := "By request, the service operation was aborted" + afterStep(node.ServiceStep)
	node.Fire("fail", "", s.now())
	s.stop(node, "abort", "", message)
}

func afterStep(step map[string]any) string {
	if len(step) == 0 {
		return ""
	}
	return ` during or after the completion of step "` + stepID(step) + `"`
}
