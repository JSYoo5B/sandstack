package compute

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const instanceTimeLayout = "2006-01-02 15:04:05"

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance.py#L307-L323
func InstanceName(server domain.Server) string {
	return fmt.Sprintf("instance-%08x", server.InstanceSequence+1)
}

// ServerStates returns the Nova vm_state, power_state, and task_state a server reports.
func ServerStates(server domain.Server) (string, int, *string) {
	status := server.Status()
	vmState, powerState := string(status), server.PowerState
	var taskState *string
	switch status {
	case domain.StatusDeleted:
		powerState = domain.PowerNoState
	case domain.StatusSoftDeleted:
		vmState = "soft-delete"
	case domain.StatusShutoff:
		vmState = "stopped"
	case domain.StatusResized:
		vmState = "resized"
	case domain.StatusRescued:
		vmState = "rescued"
	case domain.StatusBuild:
		scheduling := "scheduling"
		vmState, taskState = "building", &scheduling
	}
	if server.TaskState != "" && status != domain.StatusBuild {
		current := server.TaskState
		taskState = &current
	}
	return vmState, powerState, taskState
}

type taskStatus struct {
	name   domain.Status
	states []domain.Status
	task   string
}

// taskStatuses are the statuses that Nova derives from a task state. Every
// other status follows from the vm_state alone.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/common.py#L43-L114
var taskStatuses = []taskStatus{
	{"reboot", []domain.Status{domain.StatusActive}, taskRebooting},
	{"hard_reboot", []domain.Status{domain.StatusActive}, taskRebootingHard},
	{"password", []domain.Status{domain.StatusActive}, taskUpdatingPassword},
	{"rebuild", []domain.Status{domain.StatusActive, domain.StatusShutoff, domain.StatusError}, taskRebuilding},
	{"migrating", []domain.Status{domain.StatusActive, domain.StatusPaused}, "migrating"},
	{"resize", []domain.Status{domain.StatusActive, domain.StatusShutoff}, taskResizePrep},
	{"revert_resize", []domain.Status{domain.StatusResized}, taskResizeReverting},
}

func NovaStatus(server domain.Server) domain.Status {
	status := server.Status()
	for _, derived := range taskStatuses {
		if server.TaskState == derived.task && slices.Contains(derived.states, status) {
			return derived.name
		}
	}
	return status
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
	case "kernel_id":
		kernelID, _ := KernelImages(server.ImageMeta)
		return kernelID, true
	case "ramdisk_id":
		_, ramdiskID := KernelImages(server.ImageMeta)
		return ramdiskID, true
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
