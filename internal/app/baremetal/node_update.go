package baremetal

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var nodePatchFields = []string{
	"automated_clean", "bios_interface", "boot_interface", "chassis_uuid", "conductor_group",
	"console_interface", "deploy_interface", "description", "disable_power_off", "driver", "driver_info",
	"extra", "inspect_interface", "instance_info", "instance_name", "instance_uuid", "lessee", "maintenance",
	"management_interface", "name", "network_data", "network_interface", "owner", "power_interface",
	"properties", "protected", "protected_reason", "raid_interface", "rescue_interface", "resource_class",
	"retired", "retired_reason", "shard", "storage_interface", "vendor_interface", "parent_node",
	"firmware_interface",
}

// patchPolicies is searched in order and by prefix.
var patchPolicies = []struct{ prefix, action string }{
	{"/instance_info", "node:update_instance_info"},
	{"/extra", "node:update_extra"},
	{"/driver_info", "node:update:driver_info"},
	{"/properties", "node:update:properties"},
	{"/chassis_uuid", "node:update:chassis_uuid"},
	{"/instance_uuid", "node:update:instance_uuid"},
	{"/instance_name", "node:update_instance_info"},
	{"/lessee", "node:update:lessee"},
	{"/owner", "node:update:owner"},
	{"/driver", "node:update:driver_interfaces"},
	{"/network_data", "node:update:network_data"},
	{"/conductor_group", "node:update:conductor_group"},
	{"/name", "node:update:name"},
	{"/retired", "node:update:retired"},
	{"/shard", "node:update:shard"},
	{"/parent_node", "node:update:parent_node"},
	{"/disable_power_off", "node:update:disable_power_off"},
	{"/maintenance", "node:set_maintenance"},
}

func policiesForPatch(patch patchDocument) []string {
	var actions []string
	generic := false
	for _, operation := range patch {
		action := policyForPath(operation)
		if action == "" {
			generic = true
			continue
		}
		actions = append(actions, action)
	}
	if generic || len(actions) == 0 {
		actions = append(actions, "node:update")
	}
	return actions
}

func policyForPath(operation patchOperation) string {
	for _, policy := range patchPolicies {
		if strings.HasPrefix(operation.path, policy.prefix) {
			return policy.action
		}
	}
	field := strings.TrimLeft(operation.path, "/")
	if kind, ok := strings.CutSuffix(field, "_interface"); ok && slices.Contains(InterfaceTypes, kind) {
		return "node:update:driver_interfaces"
	}
	if strings.HasPrefix(operation.path, "/automated_clean") {
		if enabled, err := ParseBoolean("automated_clean", operation.value); err == nil && !enabled {
			return "node:disable_cleaning"
		}
	}
	return ""
}

// UpdateNode applies a JSON Patch.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (s *Service) UpdateNode(caller Caller, ident string, body any, resetInterfaces *bool) (NodeView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	patch, err := parsePatch(body)
	if err != nil {
		return NodeView{}, err
	}
	reset := resetInterfaces != nil && *resetInterfaces
	if resetInterfaces != nil && caller.Minor < 45 {
		return NodeView{}, errNotAcceptable
	}
	if err := checkNodePatch(caller, patch, reset); err != nil {
		return NodeView{}, err
	}
	actions := policiesForPatch(patch)
	stored, err := s.visibleNodeWithSuffix(caller, ident, actions[0])
	if err != nil {
		return NodeView{}, err
	}
	for _, action := range actions[1:] {
		if err := s.authorize(caller, action, ownership(stored.Owner, stored.Lessee)); err != nil {
			return NodeView{}, err
		}
	}
	if err := s.checkPatchable(caller, stored, ident, patch); err != nil {
		return NodeView{}, err
	}
	for _, name := range patch.values("/name") {
		if err := checkNodeName(caller, name, "Node "+escapePercent(ident)+
			": Cannot change name to invalid name '%s'"); err != nil {
			return NodeView{}, err
		}
	}
	updated, err := s.patchedNode(caller, stored, ident, patch)
	if err != nil {
		return NodeView{}, err
	}
	if err := s.commitNode(stored, updated, reset); err != nil {
		return NodeView{}, err
	}
	return s.view(caller, stored), nil
}

func escapePercent(value string) string { return strings.ReplaceAll(value, "%", "%%") }

func checkNodePatch(caller Caller, patch patchDocument, reset bool) error {
	if err := patch.checkFields(nodePatchFields); err != nil {
		return err
	}
	for _, field := range hiddenNodeFields(caller.Minor) {
		if len(patch.values("/"+field)) > 0 {
			return errNotAcceptable
		}
	}
	if reset && len(patch.values("/driver")) == 0 {
		return invalid("The reset_interfaces parameter can only be used when changing the node's driver.")
	}
	if values := patch.values("/description"); len(values) > 0 {
		if description, _ := values[0].(string); len([]rune(description)) > maximumDescription {
			return invalid("Cannot update node with description exceeding %d characters", maximumDescription)
		}
	}
	for _, value := range patch.values("/network_data") {
		if best, refused := bestMatch(networkDataSchema.errors(value, nil)); refused {
			return invalid("Invalid network_data: %s ", best.message)
		}
	}
	return nil
}

func (s *Service) checkPatchable(caller Caller, node *domain.Node, ident string, patch patchDocument) error {
	if node.Maintenance && len(patch) == 1 && patch[0].op == "remove" &&
		patch[0].path == "/instance_uuid" && !patch[0].hasValue {
		return nil
	}
	switch {
	case node.InTransition():
		return conflict("Node %s can not be updated while a state transition is in progress.", ident)
	case node.ProvisionState == domain.StateInspecting && caller.Minor >= 39:
		return conflict(`Cannot update node "%s" while it is in state "inspecting".`, node.UUID)
	case len(patch.values("/owner")) == 0:
		return nil
	}
	if node.ProvisionState == domain.StateActive {
		err := s.authorize(caller, "node:update_owner_provisioned", ownership(node.Owner, node.Lessee))
		if err != nil && kindOf(err) != KindForbidden {
			return err
		}
		if err != nil {
			return conflict(`Cannot update owner of node "%s" while it is in state "active".`, node.UUID)
		}
	}
	if allocation := s.allocations[node.AllocationID]; allocation != nil && allocation.Owner != nil {
		return conflict(`Cannot update owner of node "%s" while it is allocated to an allocation with an  owner.`,
			node.UUID)
	}
	return nil
}

// patchedNode returns the node that the patch describes.
func (s *Service) patchedNode(
	caller Caller, stored *domain.Node, ident string, patch patchDocument,
) (*domain.Node, error) {
	attributes := NodeAttributes(stored.Clone())
	attributes["chassis_uuid"] = optional(stored.ChassisUUID)
	patched, err := patch.apply(attributes)
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(patched, func(field string, _ any) bool {
		_, known := nodePatchSchema.properties[field]
		return !known
	})
	if err := checkNodeBody(nodePatchSchema, "patch", patched); err != nil {
		return nil, err
	}
	links := map[string]any{"chassis_uuid": patched["chassis_uuid"], "owner": optional(stored.Owner)}
	if parents := patch.values("/parent_node"); len(parents) > 0 {
		links["parent_node"] = parents[0]
	}
	if err := s.checkNodeLinks(caller, links); err != nil {
		return nil, err
	}
	if parent := links["parent_node"]; parent != nil && parent != stored.UUID {
		patched["parent_node"] = parent
	}

	updated := stored.Clone()
	store(&updated, patched)
	if stored.ChassisUUID != nil && updated.ChassisUUID == nil && caller.Minor < 25 {
		return nil, errNotAcceptable
	}
	if !reflect.DeepEqual(updated.InstanceInfo, stored.InstanceInfo) && updated.InstanceName == nil {
		if name, _ := updated.InstanceInfo["display_name"].(string); name != "" {
			updated.InstanceName = &name
		}
	}
	if stored.Driver != updated.Driver && stored.ConsoleEnabled {
		return nil, conflict("Node %s can not update the driver while the console is enabled. "+
			"Please stop the console first.", ident)
	}
	return &updated, checkConductor(&updated)
}

// commitNode applies the rules of the conductor's update_node.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/manager.py
func (s *Service) commitNode(stored, updated *domain.Node, resetInterfaces bool) error {
	if stored.Maintenance && !updated.Maintenance {
		updated.MaintenanceReason, updated.Fault = nil, ""
	}
	if err := checkProtection(stored, updated); err != nil {
		return err
	}
	allowed := strings.Join(domain.InterfaceUpdateStates, ", ")
	inAllowedState := slices.Contains(domain.InterfaceUpdateStates, updated.ProvisionState)
	for _, kind := range InterfaceTypes {
		if stored.Interfaces[kind] == updated.Interfaces[kind] {
			if resetInterfaces && stored.Driver != updated.Driver {
				delete(updated.Interfaces, kind)
			}
			continue
		}
		if !inAllowedState && !updated.Maintenance {
			return conflict("Node %s can not have %s_interface updated unless it is in one of allowed (%s) states "+
				"or in maintenance mode. Current state is '%s'.", updated.UUID, kind, allowed, updated.ProvisionState)
		}
	}
	if err := chooseInterfaces(updated); err != nil {
		return err
	}
	if err := lock(stored); err != nil {
		return err
	}

	instanceChanged := !equalText(stored.InstanceUUID, updated.InstanceUUID)
	releasing := instanceChanged && updated.InstanceUUID == nil && stored.AllocationID != ""
	switch {
	case instanceChanged && updated.InstanceUUID != nil && stored.InstanceUUID != nil:
		return conflict("Node %s is associated with instance %s.", stored.UUID, *stored.InstanceUUID)
	case stored.ResourceClass != nil && !equalText(stored.ResourceClass, updated.ResourceClass) && !inAllowedState:
		return conflict("Node %s can not have resource_class updated unless it is in one of allowed (%s) states. "+
			"Current state is '%s'.", stored.UUID, allowed, stored.ProvisionState)
	case releasing && !stored.Maintenance && !inAllowedState:
		return conflict("Node %s with an allocation can not have instance_uuid removed unless it is in one of "+
			"allowed (%s) states or in maintenance mode. Current state is '%s'.",
			stored.UUID, allowed, stored.ProvisionState)
	}
	if !reflect.DeepEqual(stored.Properties, updated.Properties) {
		if err := checkProperties(updated); err != nil {
			return err
		}
	}
	if err := s.checkUniqueNode(updated); err != nil {
		return err
	}
	if releasing {
		delete(s.allocations, stored.AllocationID)
		updated.AllocationID = ""
	}
	*stored = *updated
	s.touch(stored)
	return nil
}

func checkProtection(stored, updated *domain.Node) error {
	if stored.Protected != updated.Protected {
		protectable := updated.ProvisionState == domain.StateActive || updated.ProvisionState == domain.StateRescue
		switch {
		case !updated.Protected:
			updated.ProtectedReason = nil
		case !protectable:
			return conflict("Node %s can only be made protected in provision states 'active' or 'rescue', "+
				"the current state is '%s'", updated.UUID, updated.ProvisionState)
		}
	}
	if !equalText(stored.ProtectedReason, updated.ProtectedReason) && hasText(updated.ProtectedReason) &&
		!updated.Protected {
		return invalid("The protected_reason field can only be set when protected is True")
	}
	if stored.Retired != updated.Retired {
		switch {
		case !updated.Retired:
			updated.RetiredReason = nil
		case updated.ProvisionState == domain.StateAvailable:
			return conflict("Node %s can not have 'retired' set in provision state 'available', "+
				"the current state is 'available'", updated.UUID)
		}
	}
	if !equalText(stored.RetiredReason, updated.RetiredReason) && hasText(updated.RetiredReason) && !updated.Retired {
		return invalid("The retired_reason field can only be set when retired is True")
	}
	return nil
}

func equalText(a, b *string) bool { return optional(a) == optional(b) }

func hasText(value *string) bool { return value != nil && *value != "" }

// DeleteNode removes a node with its ports, port groups, volumes, allocation and history.
func (s *Service) DeleteNode(caller Caller, ident string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNodeWithSuffix(caller, ident, "node:delete")
	var refusal *Error
	if errors.As(err, &refusal) && refusal.Kind == KindForbidden {
		node, err = s.visibleNodeWithSuffix(caller, ident, "node:delete:self_owned_node")
	}
	if err != nil {
		return err
	}
	if err := lock(node); err != nil {
		return err
	}
	switch {
	case !node.Maintenance && node.InstanceUUID != nil:
		return conflict("Node %s is associated with instance %s.", node.UUID, *node.InstanceUUID)
	case node.Protected:
		return protectedNode(node)
	case !node.Maintenance && !slices.Contains(domain.DeleteAllowedStates, node.ProvisionState):
		states := make([]string, len(domain.DeleteAllowedStates))
		for i, state := range domain.DeleteAllowedStates {
			states[i] = pythontext.Repr(state)
		}
		return conflict(`Can not delete node "%s" while it is in provision state "%s". Valid provision states to `+
			`perform deletion are: "(%s)", or set the node into maintenance mode`,
			node.UUID, node.ProvisionState, strings.Join(states, ", "))
	}
	maps.DeleteFunc(s.ports, func(_ string, port *domain.Port) bool { return port.NodeUUID == node.UUID })
	maps.DeleteFunc(s.portgroups, func(_ string, group *domain.Portgroup) bool { return group.NodeUUID == node.UUID })
	s.removeVolumes(node)
	delete(s.allocations, node.AllocationID)
	delete(s.history, node.UUID)
	delete(s.nodes, node.UUID)
	return nil
}

func protectedNode(node *domain.Node) error {
	return refuse(KindForbidden, "Node %s is protected and cannot be undeployed, rebuilt or deleted", node.UUID)
}

// SetMaintenance changes the maintenance flag. Leaving maintenance clears the
// reason and the fault.
func (s *Service) SetMaintenance(caller Caller, ident string, enabled bool, reason *string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	action := "node:clear_maintenance"
	if enabled {
		action = "node:set_maintenance"
	}
	stored, err := s.visibleNode(caller, ident, action)
	if err != nil {
		return err
	}
	updated := stored.Clone()
	updated.Maintenance, updated.MaintenanceReason = enabled, reason
	return s.commitNode(stored, &updated, false)
}
