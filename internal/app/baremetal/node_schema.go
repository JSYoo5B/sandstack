package baremetal

import (
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

// InterfaceTypes are the hardware interfaces of a node.
var InterfaceTypes = []string{
	"bios", "boot", "console", "deploy", "firmware", "inspect", "management",
	"network", "power", "raid", "rescue", "storage", "vendor",
}

// EnabledInterface is the implementation that SandStack enables for a type.
func EnabledInterface(kind string) string {
	switch kind {
	case "network":
		return "noop"
	case "vendor":
		return "no-vendor"
	default:
		return "fake"
	}
}

const (
	maximumDescription = 4096
)

// nodeSchema is the schema of a create request.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
var nodeSchema = func() objectSchema {
	properties := map[string]property{
		"driver":         textField,
		"description":    {types: nullableText.types, maxLength: maximumDescription},
		"instance_name":  {types: nullableText.types, minLength: 1, maxLength: 255},
		"parent_node":    {types: nullableText.types, maxLength: 36},
		"resource_class": {types: nullableText.types, maxLength: 80},
	}
	for _, name := range []string{
		"boot_mode", "chassis_uuid", "conductor_group", "instance_uuid", "lessee", "name", "owner",
		"retired_reason", "shard", "uuid",
	} {
		properties[name] = nullableText
	}
	for _, name := range []string{
		"automated_clean", "console_enabled", "disable_power_off", "maintenance", "retired", "secure_boot",
	} {
		properties[name] = nullableBoolean
	}
	for _, name := range []string{"driver_info", "extra", "instance_info", "properties"} {
		properties[name] = nullableObject
	}
	properties["network_data"] = property{check: refuseNetworkData}
	for _, kind := range InterfaceTypes {
		properties[kind+"_interface"] = nullableText
	}
	return objectSchema{properties: properties, required: []string{"driver"}}
}()

var nodePatchSchema = withFields(nodeSchema, map[string]property{
	"protected": nullableBoolean, "protected_reason": nullableText,
})

var (
	nodeBooleans = []string{
		"automated_clean", "console_enabled", "disable_power_off", "maintenance", "protected", "retired",
	}
	nodeUUIDs = []string{"chassis_uuid", "instance_uuid", "uuid"}
)

// networkDataSchema is the outline of Ironic's schema, whose links, networks,
// and services SandStack does not look into.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/network-data-schema.json
var networkDataSchema = objectSchema{
	open: true, required: []string{"links", "networks", "services"},
	properties: map[string]property{
		"links": {types: []string{"array"}}, "networks": {types: []string{"array"}},
		"services": {types: []string{"array"}},
	},
}

func refuseNetworkData(value any) string {
	document, isObject := value.(map[string]any)
	if value == nil || isObject && len(document) == 0 || networkDataSchema.refusal(value) == "" {
		return ""
	}
	return Repr(value) + " is not valid under any of the given schemas"
}

// checkNodeBody validates a body and turns its booleans into Go ones.
func checkNodeBody(schema objectSchema, name string, body map[string]any) error {
	if err := schema.check(name, body); err != nil {
		return err
	}
	return coerce(body, nodeBooleans, nodeUUIDs)
}

func coerce(body map[string]any, booleans, identifiers []string) error {
	for _, field := range booleans {
		if value := body[field]; value != nil {
			parsed, err := ParseBoolean(field, value)
			if err != nil {
				return err
			}
			body[field] = parsed
		}
	}
	for _, field := range identifiers {
		if value := body[field]; value != nil {
			if err := checkUUID(field, value); err != nil {
				return err
			}
		}
	}
	return nil
}

// nodeFieldVersions are the microversions that introduced a node field.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/utils.py
var nodeFieldVersions = map[string]int{
	"driver_internal_info": 3, "name": 5, "inspection_finished_at": 6, "inspection_started_at": 6,
	"clean_step": 7, "raid_config": 12, "target_raid_config": 12, "network_interface": 20,
	"resource_class": 21, "boot_interface": 31, "console_interface": 31, "deploy_interface": 31,
	"inspect_interface": 31, "management_interface": 31, "power_interface": 31, "raid_interface": 31,
	"vendor_interface": 31, "storage_interface": 33, "traits": 37, "rescue_interface": 38,
	"bios_interface": 40, "fault": 42, "deploy_step": 44, "conductor_group": 46, "automated_clean": 47,
	"protected": 48, "protected_reason": 48, "conductor": 49, "owner": 50, "description": 51,
	"allocation_uuid": 52, "events": 54, "retired": 61, "retired_reason": 61, "lessee": 65,
	"network_data": 66, "boot_mode": 75, "secure_boot": 75, "shard": 82, "parent_node": 83,
	"firmware_interface": 86, "service_step": 87, "disable_power_off": 95, "instance_name": 104,
	"health": 109,
}

// HidesNodeField reports whether a microversion does not know a node field.
func HidesNodeField(minor int, field string) bool { return minor < nodeFieldVersions[field] }

func hiddenNodeFields(minor int) []string {
	var hidden []string
	for _, field := range slices.Sorted(maps.Keys(nodeFieldVersions)) {
		if HidesNodeField(minor, field) {
			hidden = append(hidden, field)
		}
	}
	return hidden
}

// NodeAttributes are the fields of the node object, under the names that
// Ironic gives them.
func NodeAttributes(node domain.Node) map[string]any {
	attributes := map[string]any{
		"id": node.ID, "uuid": node.UUID, "created_at": timeText(&node.CreatedAt), "updated_at": timeText(node.UpdatedAt),
		"automated_clean": nil, "boot_mode": nil, "clean_step": document(node.CleanStep),
		"conductor_group": node.ConductorGroup, "console_enabled": node.ConsoleEnabled,
		"deploy_step": document(node.DeployStep),
		"description": optional(node.Description), "disable_power_off": node.DisablePowerOff, "driver": node.Driver,
		"driver_info": document(node.DriverInfo), "driver_internal_info": document(node.Internal),
		"extra": document(node.Extra), "fault": orNull(node.Fault), "health": nil,
		"inspection_finished_at": timeText(node.InspectionFinishedAt),
		"inspection_started_at":  timeText(node.InspectionStartedAt),
		"instance_info":          document(node.InstanceInfo), "instance_name": optional(node.InstanceName),
		"instance_uuid": optional(node.InstanceUUID), "last_error": orNull(node.LastError),
		"lessee": optional(node.Lessee), "maintenance": node.Maintenance,
		"maintenance_reason": optional(node.MaintenanceReason), "name": optional(node.Name),
		"network_data": document(node.NetworkData), "owner": optional(node.Owner),
		"parent_node": optional(node.ParentNode), "power_state": orNull(node.PowerState),
		"properties": document(node.Properties), "protected": node.Protected,
		"protected_reason": optional(node.ProtectedReason), "provision_state": node.ProvisionState,
		"provision_updated_at": timeText(node.ProvisionUpdatedAt), "raid_config": document(node.RAIDConfig),
		"reservation": orNull(node.Reservation), "resource_class": optional(node.ResourceClass),
		"retired": node.Retired, "retired_reason": optional(node.RetiredReason), "secure_boot": nil,
		"service_step": document(node.ServiceStep), "shard": optional(node.Shard),
		"target_power_state":     orNull(node.TargetPowerState),
		"target_provision_state": orNull(node.TargetProvisionState),
		"target_raid_config":     document(node.TargetRAID), "traits": append([]string{}, node.Traits...),
	}
	if node.AutomatedClean != nil {
		attributes["automated_clean"] = *node.AutomatedClean
	}
	for _, kind := range InterfaceTypes {
		attributes[kind+"_interface"] = orNull(node.Interfaces[kind])
	}
	return attributes
}

func document(value map[string]any) map[string]any {
	if value == nil {
		return map[string]any{}
	}
	return value
}

// store copies the client's fields of a validated body into the node.
func store(node *domain.Node, body map[string]any) {
	for field, target := range map[string]**string{
		"chassis_uuid": &node.ChassisUUID, "description": &node.Description, "instance_name": &node.InstanceName,
		"instance_uuid": &node.InstanceUUID, "lessee": &node.Lessee, "name": &node.Name, "owner": &node.Owner,
		"parent_node": &node.ParentNode, "protected_reason": &node.ProtectedReason,
		"resource_class": &node.ResourceClass, "retired_reason": &node.RetiredReason, "shard": &node.Shard,
	} {
		*target = textOf(body[field])
	}
	for field, target := range map[string]*map[string]any{
		"driver_info": &node.DriverInfo, "extra": &node.Extra, "instance_info": &node.InstanceInfo,
		"network_data": &node.NetworkData, "properties": &node.Properties,
	} {
		*target = domain.CloneDocument(documentOf(body[field]))
	}
	for field, target := range map[string]*bool{
		"console_enabled": &node.ConsoleEnabled, "disable_power_off": &node.DisablePowerOff, "maintenance": &node.Maintenance,
		"protected": &node.Protected, "retired": &node.Retired,
	} {
		*target, _ = body[field].(bool)
	}
	node.AutomatedClean = nil
	if value, ok := body["automated_clean"].(bool); ok {
		node.AutomatedClean = &value
	}
	node.Driver, _ = body["driver"].(string)
	group, _ := body["conductor_group"].(string)
	node.ConductorGroup = strings.ToLower(group)
	node.Interfaces = map[string]string{}
	for _, kind := range InterfaceTypes {
		if name, ok := body[kind+"_interface"].(string); ok {
			node.Interfaces[kind] = name
		}
	}
}

func textOf(value any) *string {
	if value, ok := value.(string); ok {
		return &value
	}
	return nil
}
