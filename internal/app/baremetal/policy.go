package baremetal

import (
	"errors"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

// The composite checks of Ironic's policy.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/policy.py
const (
	systemAdmin   = "role:admin and system_scope:all"
	systemMember  = "(role:member and system_scope:all) or rule:service_role"
	systemReader  = "(role:reader and system_scope:all) or (role:service and system_scope:all) or rule:service_role"
	systemService = "role:service and system_scope:all"

	projectAdmin   = "role:admin and project_id:%(node.owner)s"
	projectMember  = "role:member and (project_id:%(node.owner)s or project_id:%(node.lessee)s)"
	projectReader  = "role:reader and (project_id:%(node.owner)s or project_id:%(node.lessee)s)"
	projectService = "role:service and project_id:%(node.owner)s"
	ownerManager   = "role:manager and project_id:%(node.owner)s"
	ownerMember    = "role:member and project_id:%(node.owner)s"
	ownerReader    = "role:reader and project_id:%(node.owner)s"
	lesseeAdmin    = "role:admin and project_id:%(node.lessee)s"
	lesseeManager  = "role:manager and project_id:%(node.lessee)s"

	systemOrProjectMember = "(" + systemMember + ") or (" + projectMember + ") or (" + systemService + ")"
	systemOrProjectReader = "(" + systemReader + ") or (" + projectReader + ") or (" + projectService + ")"
	systemOrOwnerOrLessee = "(" + systemMember + ") or (" + systemService + ") or (" + ownerMember +
		") or (" + lesseeAdmin + ") or (" + lesseeManager + ") or (" + projectService + ")"
	systemAdminOrOwnerAdmin = "(" + systemAdmin + ") or (" + systemService + ") or (" + projectAdmin +
		") or (" + ownerManager + ") or (" + projectService + ")"
	systemMemberOrOwnerAdmin = "(" + systemMember + ") or (" + systemService + ") or (" + projectAdmin +
		") or (" + ownerManager + ") or (" + projectService + ")"
	systemMemberOrOwnerMember = "(" + systemMember + ") or (" + systemService + ") or (" + ownerMember +
		") or (" + projectService + ")"
	systemOrOwnerReader = "(" + systemReader + ") or (" + systemService + ") or (" + ownerReader +
		") or (" + projectService + ")"

	allocationMember  = "(" + systemMember + ") or (role:member and project_id:%(allocation.owner)s)"
	allocationReader  = "(" + systemReader + ") or (role:reader and project_id:%(allocation.owner)s)"
	allocationCreator = "(" + systemMember + ") or (role:member)"

	volumeCreator = "(" + systemMember + ") or (" + systemService + ") or (" + projectAdmin +
		") or (" + ownerManager + ") or (" + lesseeAdmin + ") or (" + lesseeManager + ") or (" + projectService + ")"
	targetPropertiesReader = "(" + systemReader + ") or (role:admin)"

	runbookAdmin   = "(" + systemMember + ") or (role:manager and project_id:%(runbook.owner)s) or role:service"
	runbookReader  = "(" + systemReader + ") or (role:reader and project_id:%(runbook.owner)s) or role:service"
	runbookCreator = "(" + systemMember + ") or role:manager or role:service"

	apiReader = "(role:reader) or (role:service)"

	policySource = "https://github.com/openstack/ironic/blob/" +
		"7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/policy.py"
)

var policyChecks = map[string]string{
	"node:create":                 "(" + systemAdmin + ") or (" + systemService + ")",
	"node:create:self_owned_node": "(role:admin) or (role:service)",
	"node:delete":                 systemAdmin,
	"node:delete:self_owned_node": projectAdmin,

	"node:list": apiReader, "node:list_all": systemReader, "node:get": systemOrProjectReader,
	"node:get:filter_threshold": systemReader, "node:get:last_error": systemOrOwnerReader,
	"node:get:reservation": systemOrOwnerReader, "node:get:driver_info": systemOrOwnerReader,
	"node:get:driver_internal_info": systemOrOwnerReader, "node:get_states": systemOrProjectReader,
	"node:inventory:get": systemOrOwnerReader, "node:validate": systemOrOwnerOrLessee,

	"node:update":       systemOrProjectMember,
	"node:update_extra": systemOrProjectMember, "node:update_instance_info": systemOrOwnerOrLessee,
	"node:update_owner_provisioned": systemAdmin,
	"node:update:driver_info":       systemMemberOrOwnerMember,
	"node:update:properties":        systemMemberOrOwnerMember,
	"node:update:chassis_uuid":      systemAdmin,
	"node:update:instance_uuid":     systemMemberOrOwnerMember,
	"node:update:lessee":            systemMemberOrOwnerMember,
	"node:update:owner":             systemMember,
	"node:update:driver_interfaces": systemMemberOrOwnerAdmin,
	"node:update:network_data":      systemMemberOrOwnerMember,
	"node:update:conductor_group":   systemMember,
	"node:update:name":              systemMemberOrOwnerMember,
	"node:update:retired":           systemMemberOrOwnerMember,
	"node:update:shard":             systemAdmin,
	"node:update:parent_node":       systemMember,
	"node:update:disable_power_off": systemAdmin,
	"node:disable_cleaning":         systemAdmin,

	"node:set_maintenance": systemOrOwnerOrLessee, "node:clear_maintenance": systemOrOwnerOrLessee,
	"node:get_boot_device": systemMemberOrOwnerAdmin, "node:set_boot_device": systemMemberOrOwnerAdmin,
	"node:inject_nmi": systemMemberOrOwnerAdmin, "node:set_power_state": systemOrProjectMember,
	"node:set_boot_mode": systemOrProjectMember, "node:set_secure_boot": systemOrProjectMember,
	"node:set_provision_state":               systemOrOwnerOrLessee,
	"node:set_provision_state:clean_steps":   systemOrOwnerOrLessee,
	"node:set_provision_state:service_steps": systemOrOwnerOrLessee,
	"node:set_raid_state":                    systemMemberOrOwnerMember,
	"node:get_console":                       systemMemberOrOwnerMember,
	"node:set_console_state":                 systemMemberOrOwnerMember,
	"node:vif:list":                          systemOrProjectReader,
	"node:vif:attach":                        systemOrOwnerOrLessee,
	"node:vif:detach":                        systemOrOwnerOrLessee,
	"node:traits:list":                       systemOrProjectReader,
	"node:traits:set":                        systemMemberOrOwnerAdmin,
	"node:traits:delete":                     systemMemberOrOwnerAdmin,
	"node:bios:get":                          systemOrProjectReader,
	"node:firmware:get":                      systemOrProjectReader,
	"node:vendor_passthru":                   systemAdmin,
	"node:history:get":                       systemOrOwnerReader,
	"node:vmedia:attach":                     systemOrProjectMember,
	"node:vmedia:detach":                     systemOrProjectMember,
	"node:vmedia:get":                        systemOrProjectReader,

	"port:get": systemOrProjectReader, "port:list": apiReader, "port:list_all": systemReader,
	"port:create": systemAdminOrOwnerAdmin, "port:delete": systemAdminOrOwnerAdmin,
	"port:update": systemMemberOrOwnerAdmin,

	"portgroup:get": systemOrProjectReader, "portgroup:list": apiReader, "portgroup:list_all": systemReader,
	"portgroup:create": systemAdminOrOwnerAdmin, "portgroup:delete": systemAdminOrOwnerAdmin,
	"portgroup:update": systemMemberOrOwnerAdmin,

	"chassis:get": systemReader, "chassis:create": systemAdmin, "chassis:delete": systemAdmin,
	"chassis:update": systemMember, "shards:get": systemReader,

	"driver:get": systemReader, "driver:get_properties": systemReader,
	"driver:get_raid_logical_disk_properties": systemReader, "driver:vendor_passthru": systemAdmin,
	"conductor:get": systemReader,

	"allocation:get": allocationReader, "allocation:list": apiReader,
	"allocation:list_all": systemReader, "allocation:create": allocationCreator,
	"allocation:create_restricted": systemMember, "allocation:delete": allocationMember,
	"allocation:update": allocationMember,

	"volume:list_all": systemReader, "volume:list": apiReader, "volume:get": systemOrProjectReader,
	"volume:create": volumeCreator, "volume:delete": volumeCreator, "volume:update": systemOrOwnerOrLessee,
	"volume:view_target_properties": targetPropertiesReader,

	"deploy_template:get": systemReader, "deploy_template:create": systemAdmin,
	"deploy_template:delete": systemAdmin, "deploy_template:update": systemAdmin,

	"runbook:get": runbookReader, "runbook:list": apiReader, "runbook:list_all": systemReader,
	"runbook:create": runbookCreator, "runbook:delete": runbookAdmin, "runbook:update": runbookAdmin,
	"runbook:update:public": systemMember, "runbook:update:owner": systemMember, "runbook:use": runbookAdmin,

	"inspection_rule:get": systemReader, "inspection_rule:create": systemAdmin,
	"inspection_rule:update": systemAdmin, "inspection_rule:delete": systemAdmin,

	"node:get_indicator_state": systemOrProjectReader, "node:set_indicator_state": systemMemberOrOwnerMember,
}

var systemOnly = map[string]bool{
	"node:update_owner_provisioned": true, "driver:get": true, "driver:get_properties": true,
	"driver:get_raid_logical_disk_properties": true, "driver:vendor_passthru": true,
	"chassis:get": true, "chassis:create": true, "chassis:delete": true, "chassis:update": true,
}

func newPolicy() (*policy.Enforcer, error) {
	// The rule matches the service role in the project named "service" only when
	// rbac_service_role_elevated_access is on, and that is off by default.
	//
	// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/context.py#L45-L53
	rules := []policy.RuleDefault{{Name: "service_role", Check: "!", Source: policySource}}
	for action, check := range policyChecks {
		scopes := []string{"system", "project"}
		if systemOnly[action] {
			scopes = scopes[:1]
		}
		rules = append(rules, policy.RuleDefault{
			Name: "baremetal:" + action, Check: check, ScopeTypes: scopes, Source: policySource,
		})
	}
	return policy.NewEnforcer(rules)
}

// Caller is the authenticated requester and the microversion it asked for.
type Caller struct {
	Credentials policy.Credentials
	Minor       int
	// JSONSuffix says that the router cut ".json" from the path, so that a
	// name ending in it is tried as well.
	JSONSuffix bool
}

func (c Caller) system() bool { return c.Credentials.SystemScope != "" }

func (c Caller) project() string { return c.Credentials.ProjectID }

// authorize enforces one rule. Ironic does not catch the scope refusal of
// oslo.policy, which makes it an internal error.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/policy.py
func (s *Service) authorize(caller Caller, action string, target map[string]any) error {
	action = "baremetal:" + action
	err := s.policy.Enforce(action, target, caller.Credentials.Values())
	if err == nil {
		return nil
	}
	if errors.Is(err, policy.ErrInvalidScope) {
		return refuse(KindInternal, `"%s": "%s" requires a scope of %s, request was made with %s scope.`,
			action, policyChecks[strings.TrimPrefix(action, "baremetal:")], scopeRepr(action),
			policy.TokenScope(caller.Credentials.Values()))
	}
	return refuse(KindForbidden, "Access was denied to the following resource: %s", action)
}

func scopeRepr(action string) string {
	if systemOnly[strings.TrimPrefix(action, "baremetal:")] {
		return "['system']"
	}
	return "['system', 'project']"
}

func (s *Service) allows(caller Caller, action string, target map[string]any) bool {
	return s.authorize(caller, action, target) == nil
}

func ownership(owner, lessee *string) map[string]any {
	return map[string]any{"node.owner": optional(owner), "node.lessee": optional(lessee)}
}
