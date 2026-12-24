package baremetal

import (
	"math/big"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

// SetPower asks for a power state.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (s *Service) SetPower(caller Caller, ident, target string, timeout *big.Int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:set_power_state")
	if err != nil {
		return err
	}
	soft := target == domain.SoftReboot || target == domain.SoftPowerOff
	if caller.Minor < 27 && (soft || timeout != nil && timeout.Sign() != 0) {
		return errNotAcceptable
	}
	if timeout != nil && timeout.Sign() <= 0 {
		return invalid("timeout has to be positive integer")
	}
	const refusal = `The requested action "%s" can not be performed on node "%s" while it is in state "%s".`
	known := []string{domain.PowerOn, domain.PowerOff, domain.Reboot, domain.SoftReboot, domain.SoftPowerOff}
	turnsOff := target == domain.PowerOff || target == domain.SoftPowerOff
	switch {
	case !slices.Contains(known, target):
		return invalid(refusal, target, ident, pythonString(orNull(node.PowerState)))
	case node.ProvisionState == domain.StateCleanWait || node.ProvisionState == domain.StateCleaning:
		return invalid(refusal, target, ident, node.ProvisionState)
	case turnsOff && node.DisablePowerOff:
		return conflict("Failed to set node power state to %s.", target)
	}
	if err := lock(node); err != nil {
		return err
	}
	node.LastError, node.PowerUserID = "", caller.Credentials.UserID
	node.TargetPowerState = domain.PowerOn
	if turnsOff {
		node.TargetPowerState = domain.PowerOff
	}
	node.PendingPowerOperation = true
	if s.hold {
		node.Reservation = ConductorHost
		s.touch(node)
		return nil
	}
	s.finishPower(node, false, "")
	return nil
}

func (s *Service) finishPower(node *domain.Node, failed bool, reason string) {
	target := node.TargetPowerState
	node.PendingPowerOperation, node.TargetPowerState, node.Reservation = false, "", ""
	if failed {
		node.LastError = "Failed to change power state to '" + target + "' by '" + target + "': " + reason
		s.recordFor(node.PowerUserID, node, "UNKNOWN", node.LastError, true)
	} else {
		node.PowerState = target
	}
	s.touch(node)
}

// CheckNode authorizes a request whose answer does not depend on the node.
func (s *Service) CheckNode(caller Caller, ident, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.visibleNode(caller, ident, action)
	return err
}

// ConsoleEnabled reports whether the console of a node is on.
func (s *Service) ConsoleEnabled(caller Caller, ident string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:get_console")
	return err == nil && node.ConsoleEnabled, err
}

// SetConsole turns the fake console on or off, which nothing connects to.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/manager.py
func (s *Service) SetConsole(caller Caller, ident string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:set_console_state")
	if err != nil || node.ConsoleEnabled == enabled {
		return err
	}
	if err := lock(node); err != nil {
		return err
	}
	node.ConsoleEnabled, node.LastError = enabled, ""
	s.touch(node)
	return nil
}

// SetBootDevice accepts the device that the fake management interface knows,
// which does not remember it.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/drivers/modules/fake.py
func (s *Service) SetBootDevice(caller Caller, ident, device string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.lockedNode(caller, ident, "node:set_boot_device"); err != nil {
		return err
	}
	if device != "pxe" {
		return invalid("Invalid boot device %s specified.", device)
	}
	return nil
}

// InjectNMI is refused, since the fake management interface lacks it.
func (s *Service) InjectNMI(caller Caller, ident string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if caller.Minor < 29 {
		return refuse(KindNotFound, "Resource could not be found.")
	}
	if _, err := s.visibleNode(caller, ident, "node:inject_nmi"); err != nil {
		return err
	}
	return unsupported("inject_nmi")
}

// SetBootMode records the failure of the fake management interface, which
// cannot change the boot mode, as an asynchronous error.
func (s *Service) SetBootMode(caller Caller, ident, mode string) error {
	const failure = "Failed to change boot mode to '"
	return s.refuseFirmwareChange(caller, ident, "node:set_boot_mode", func() error {
		if mode != "uefi" && mode != "bios" {
			return invalid("Invalid boot mode %s requested for node. Allowed boot modes are: bios, uefi", mode)
		}
		return nil
	}, failure+mode+": Driver "+DriverName+" does not support set_boot_mode (disabled or not implemented).")
}

// SetSecureBoot fails like SetBootMode. A null target is refused.
func (s *Service) SetSecureBoot(caller Caller, ident string, enabled *bool) error {
	return s.refuseFirmwareChange(caller, ident, "node:set_secure_boot", func() error {
		if enabled == nil {
			return invalid("Invalid secure_boot None requested for node. " +
				"Allowed secure_boot states are: True, False) ")
		}
		return nil
	},
		"Failed to change secure_boot state to '"+Repr(enabled != nil && *enabled)+"': Driver "+DriverName+
			" does not support set_secure_boot_state (disabled or not implemented).")
}

func (s *Service) refuseFirmwareChange(
	caller Caller, ident, action string, validate func() error, failure string,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, action)
	if err != nil {
		return err
	}
	if caller.Minor < 76 {
		return refuse(KindNotFound, "This endpoint is supported starting with the API version 1.76")
	}
	if err := validate(); err != nil {
		return err
	}
	if domain.IsUnstable(node.ProvisionState) {
		// Ironic raises this text without filling in the state.
		return refuse(KindConflict, "%s", "Node is in %(state)s state. Since node is transitioning, the boot mode "+
			"will not be set as this may interfere with ongoing changes and result in erroneous modification. "+
			"Try again later.")
	}
	if err := lock(node); err != nil {
		return err
	}
	node.LastError = failure
	s.touch(node)
	return nil
}

// Validation is the outcome of validating one interface.
type Validation struct {
	OK     bool
	Reason string
}

// ValidateNode checks every interface but vendor. The fake ones accept
// anything, so only the instance traits, the deploy templates that match them, and
// a cleaning runbook in driver_info can fail.
func (s *Service) ValidateNode(caller Caller, ident string) (map[string]Validation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:validate")
	if err != nil {
		return nil, err
	}
	results := map[string]Validation{}
	for _, kind := range InterfaceTypes {
		if kind != "vendor" {
			results[kind] = Validation{OK: true}
		}
	}
	if reason := checkInstanceTraits(node); reason != "" {
		results["deploy"] = Validation{Reason: reason}
	} else if _, reason := s.templateSteps(node); reason != "" {
		results["deploy"] = Validation{Reason: reason}
	} else if runbook := node.DriverInfo["cleaning_runbook"]; runbook != nil && runbook != "" && runbook != false {
		results["deploy"] = Validation{Reason: "Cannot use the runbook specified in driver_info: disallowed by configuration"}
	}
	return results, nil
}

// LogicalDiskProperties describe the fields of a logical disk.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/drivers/raid_config_schema.json
var LogicalDiskProperties = map[string]string{
	"raid_level": "RAID level for the logical disk. Valid values are 'JBOD', '0', '1', '2', '5', '6', '1+0', " +
		"'5+0' and '6+0'. Required.",
	"size_gb": "Size in GiB (Integer) for the logical disk. Use 'MAX' as size_gb if this logical disk is supposed " +
		"to use the rest of the space available. Required.",
	"volume_name": "Name of the volume to be created. If this is not specified, it will be auto-generated. Optional.",
	"is_root_volume": "Specifies whether this disk is a root volume. By default, this is False. " +
		"Optional.",
	"share_physical_disks": "Specifies whether other logical disks can share physical disks with this logical disk. " +
		"By default, this is False. Optional.",
	"disk_type": "The type of disk preferred. Valid values are 'hdd' and 'ssd'. If this is not specified, disk type " +
		"will not be a selection criterion for choosing backing physical disks. Optional.",
	"interface_type": "The interface type of disk. Valid values are 'sata', 'scsi' and 'sas'. If this is not " +
		"specified, interface type will not be a selection criterion for choosing backing physical disks. Optional.",
	"number_of_physical_disks": "Number of physical disks to use for this logical disk. By default, the driver uses " +
		"the minimum number of disks required for that RAID level. Optional.",
	"controller": "Controller to use for this logical disk. If not specified, the driver will choose a suitable " +
		"RAID controller on the bare metal node. Optional.",
	"physical_disks": "The physical disks to use for this logical disk. If not specified, the driver will choose " +
		"suitable physical disks to use. Optional.",
}

var logicalDiskSchema = objectSchema{
	required: []string{"raid_level", "size_gb"},
	properties: map[string]property{
		"raid_level": {
			types: []string{"string"}, enum: []string{"JBOD", "0", "1", "2", "5", "6", "1+0", "5+0", "6+0"},
		},
		"size_gb":     {check: refuseDiskSize},
		"volume_name": textField, "controller": textField,
		"is_root_volume": booleanField, "share_physical_disks": booleanField,
		"disk_type":      {types: []string{"string"}, enum: []string{"hdd", "ssd"}},
		"interface_type": {types: []string{"string"}, enum: []string{"sata", "scsi", "sas"}},
		"number_of_physical_disks": {types: []string{"integer"}, check: func(value any) string {
			if number, ok := parseInteger(value); ok && number.Sign() <= 0 {
				return Repr(value) + " is less than or equal to the minimum of 0"
			}
			return ""
		}},
		"physical_disks": {types: []string{"array"}},
	},
}

func refuseDiskSize(value any) string {
	number, ok := parseInteger(value)
	if value == "MAX" || jsonType(value) == "integer" && ok && number.Sign() >= 0 {
		return ""
	}
	return Repr(value) + " is not valid under any of the given schemas"
}

// SetRAIDConfig stores the wanted RAID layout, which a clean step would build.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/raid.py
func (s *Service) SetRAIDConfig(caller Caller, ident string, config map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:set_raid_state")
	if err != nil {
		return err
	}
	if caller.Minor < 12 {
		return errNotAcceptable
	}
	if err := lock(node); err != nil {
		return err
	}
	if len(config) > 0 {
		if message := raidRefusal(config); message != "" {
			return invalid("%s", message)
		}
	}
	node.TargetRAID = domain.CloneDocument(config)
	s.touch(node)
	return nil
}

func raidRefusal(config map[string]any) string {
	schema := objectSchema{
		required:   []string{"logical_disks"},
		properties: map[string]property{"logical_disks": {types: []string{"array"}}},
	}
	message := schema.refusal(config)
	disks, _ := config["logical_disks"].([]any)
	if message == "" && len(disks) == 0 {
		message = "[] should be non-empty"
	}
	roots := 0
	for _, disk := range disks {
		if message != "" {
			break
		}
		message = logicalDiskSchema.refusal(disk)
		fields := documentOf(disk)
		_, hasDisks := fields["physical_disks"]
		if _, hasController := fields["controller"]; message == "" && hasDisks && !hasController {
			message = "'controller' is a dependency of 'physical_disks'"
		}
		if fields["is_root_volume"] == true {
			roots++
		}
	}
	switch {
	case message != "":
		return "RAID config validation error: " + message
	case roots > 1:
		return "Raid config cannot have more than one root volume. " + Repr(roots) + " root volumes were specified"
	default:
		return ""
	}
}

// Inventory has no data, since SandStack inspects no hardware.
func (s *Service) Inventory(caller Caller, ident string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:inventory:get")
	if err != nil {
		return err
	}
	return refuse(KindNotFound, "Node inventory record for node %s could not be found.", node.UUID)
}

// BIOSSetting finds none, since the fake interface stores no settings.
func (s *Service) BIOSSetting(caller Caller, ident, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, err := s.visibleNode(caller, ident, "node:bios:get")
	if err != nil {
		return err
	}
	return refuse(KindNotFound, "Node %s doesn't have a BIOS setting '%s'", node.UUID, name)
}

// VendorPassthru refuses every method, since the no-vendor interface has none.
func (s *Service) VendorPassthru(caller Caller, ident, method string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.visibleNode(caller, ident, "node:vendor_passthru"); err != nil {
		return err
	}
	if method == "" {
		return invalid("Method not specified")
	}
	return invalid("No handler for method %s", method)
}

// ChangeVIF checks an attachment that the noop network interface ignores.
func (s *Service) ChangeVIF(caller Caller, ident string, body any, attach bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	action := "node:vif:detach"
	if attach {
		action = "node:vif:attach"
		schema := objectSchema{required: []string{"id"}, properties: map[string]property{"id": textField}, open: true}
		if err := schema.check("vif", body); err != nil {
			return err
		}
		id, _ := documentOf(body)["id"].(string)
		if !IsLogicalName(id) {
			return invalid("Expected UUID or name for id: %s", id)
		}
	}
	if _, err := s.lockedNode(caller, ident, action); err != nil {
		return err
	}
	_, port := documentOf(body)["port_uuid"]
	_, group := documentOf(body)["portgroup_uuid"]
	if port && group && caller.Minor >= 67 {
		return invalid("Cannot specify both port_uuid and portgroup_uuid")
	}
	return nil
}

// AuthorizeDrivers enforces a rule on the drivers, which only a system scope
// passes.
func (s *Service) AuthorizeDrivers(caller Caller, action string) error {
	return s.authorize(caller, action, nil)
}

// UnknownDriver is the refusal of a driver that is not enabled.
func UnknownDriver(name string) error {
	return refuse(KindNotFound, "Could not find the following driver(s) or hardware type(s): %s.", name)
}

// DriverVendorPassthru refuses every driver method.
func (s *Service) DriverVendorPassthru(caller Caller, driver, method string) error {
	if err := s.authorize(caller, "driver:vendor_passthru", nil); err != nil {
		return err
	}
	switch {
	case strings.TrimSpace(method) == "":
		return invalid("Method not specified")
	case driver != DriverName:
		return UnknownDriver(driver)
	}
	return invalid("No handler for method %s", method)
}

// Refuse builds a refusal for the API layer, which checks some requests before
// any state is read.
func Refuse(kind Kind, format string, args ...any) error { return refuse(kind, format, args...) }
