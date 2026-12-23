package compute

import (
	"fmt"
	"regexp"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	PowerNoState  = 0
	PowerRunning  = 1
	PowerPaused   = 3
	PowerShutdown = 4
	PowerCrashed  = 6
)

const instanceTimeLayout = "2006-01-02 15:04:05"

// InstanceName is the name Nova's instance_name_template gives the server.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance.py#L307-L323
func InstanceName(server domain.Server) string {
	return fmt.Sprintf("instance-%08x", server.InstanceSequence+1)
}

// ServerStates returns the Nova vm_state, power_state, and task_state a server reports.
func ServerStates(server domain.Server) (string, int, *string) {
	status := server.Status()
	vmState, powerState := string(status), PowerRunning
	var taskState *string
	switch status {
	case domain.StatusDeleted:
		powerState = PowerNoState
	case domain.StatusShutoff:
		vmState, powerState = "stopped", PowerShutdown
	case domain.StatusSuspended, domain.StatusShelved, domain.StatusShelvedOffloaded:
		powerState = PowerShutdown
	case domain.StatusPaused:
		powerState = PowerPaused
	case domain.StatusError:
		powerState = PowerCrashed
	case domain.StatusResized:
		vmState = "resized"
		if server.Resize != nil && server.Resize.State == domain.StatusShutoff {
			powerState = PowerShutdown
		}
	case domain.StatusRescued:
		vmState = "rescued"
	case domain.StatusBuild:
		scheduling := "scheduling"
		vmState, powerState, taskState = "building", PowerNoState, &scheduling
	}
	if server.TaskState != "" && status != domain.StatusBuild {
		current := server.TaskState
		taskState = &current
	}
	return vmState, powerState, taskState
}

// ShowsProgress reports whether Nova reports progress for the server status.
func ShowsProgress(status domain.Status) bool {
	switch status {
	case domain.StatusActive, domain.StatusBuild, domain.StatusResized:
		return true
	}
	return false
}

// AttributeFilter selects servers by the instance attributes Nova filters on.
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1826-L1838
type AttributeFilter struct {
	UserID    *string
	VMState   *string
	TaskState *string
	Host      *string
	Patterns  map[string]*regexp.Regexp
}

func (f AttributeFilter) matches(server domain.Server) bool {
	vmState, powerState, taskState := ServerStates(server)
	if (f.UserID != nil && server.UserID != *f.UserID) || (f.VMState != nil && vmState != *f.VMState) ||
		(f.TaskState != nil && (taskState == nil || *taskState != *f.TaskState)) ||
		(f.Host != nil && (!server.Placed || *f.Host != ComputeHost)) {
		return false
	}
	for column, pattern := range f.Patterns {
		value, present := instanceColumn(server, column, powerState)
		if !present || !pattern.MatchString(value) {
			return false
		}
	}
	return true
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1963-L1993
func instanceColumn(server domain.Server, column string, powerState int) (string, bool) {
	switch column {
	case "hostname":
		return Hostname(server), true
	case "availability_zone":
		return server.AvailabilityZone, server.AvailabilityZone != ""
	case "config_drive":
		return configDriveValue(server), true
	case "kernel_id", "ramdisk_id":
		return "", true
	case "node":
		return ComputeHost, server.Placed
	case "display_description":
		if server.Description == nil {
			return "", false
		}
		return *server.Description, true
	case "locked_by":
		return server.LockedBy, server.LockedBy != ""
	case "root_device_name":
		return server.RootDevice(), !server.LaunchedAt.IsZero()
	case "auto_disk_config":
		if server.AutoDiskConfig {
			return "1", true
		}
		return "0", true
	case "launch_index":
		return strconv.Itoa(server.LaunchIndex), true
	case "access_ip_v4":
		return server.AccessIPv4, server.AccessIPv4 != ""
	case "access_ip_v6":
		return server.AccessIPv6, server.AccessIPv6 != ""
	case "key_name":
		return server.KeyName, server.KeyName != ""
	case "created_at":
		return server.CreatedAt.UTC().Format(instanceTimeLayout), true
	case "launched_at":
		return server.LaunchedAt.UTC().Format(instanceTimeLayout), !server.LaunchedAt.IsZero()
	case "terminated_at":
		return server.TerminatedAt.UTC().Format(instanceTimeLayout), !server.TerminatedAt.IsZero()
	case "power_state":
		return strconv.Itoa(powerState), true
	case "progress":
		return "0", ShowsProgress(server.Status())
	}
	return "", false
}
