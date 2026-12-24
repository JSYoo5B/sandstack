package baremetal

import (
	"maps"
	"slices"
	"time"
)

// Node is an enrolled machine. SandStack keeps what a client stored about it
// and never contacts the hardware that DriverInfo describes.
type Node struct {
	ID        int
	UUID      string
	CreatedAt time.Time
	UpdatedAt *time.Time

	Name         *string
	Description  *string
	InstanceUUID *string
	InstanceName *string
	Owner        *string
	Lessee       *string
	Shard        *string
	ParentNode   *string
	ChassisUUID  *string
	AllocationID string

	Driver         string
	Interfaces     map[string]string
	ConductorGroup string
	ResourceClass  *string
	Properties     map[string]any
	DriverInfo     map[string]any
	InstanceInfo   map[string]any
	Extra          map[string]any
	NetworkData    map[string]any
	Internal       map[string]any
	RAIDConfig     map[string]any
	TargetRAID     map[string]any
	Traits         []string

	AutomatedClean    *bool
	ConsoleEnabled    bool
	DisablePowerOff   bool
	Maintenance       bool
	MaintenanceReason *string
	Fault             string
	Protected         bool
	ProtectedReason   *string
	Retired           bool
	RetiredReason     *string

	PowerState            string
	TargetPowerState      string
	ProvisionState        string
	TargetProvisionState  string
	ProvisionUpdatedAt    *time.Time
	InspectionStartedAt   *time.Time
	InspectionFinishedAt  *time.Time
	CleanStep             map[string]any
	DeployStep            map[string]any
	ServiceStep           map[string]any
	LastError             string
	Reservation           string
	PendingOperation      *Operation
	PendingPowerOperation bool
	OperationUserID       string
	PowerUserID           string
}

// Operation is conductor work that has not finished.
type Operation struct {
	Kind  string
	Steps []map[string]any
	// DisableRamdisk refuses the steps that need the ramdisk.
	DisableRamdisk bool
}

// Fire moves the node through the machine. A non-empty target replaces the
// default target of the new state, as a manual clean does.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/fsm.py
func (n *Node) Fire(event, target string, now time.Time) bool {
	next, ok := machine[n.ProvisionState].events[event]
	if !ok {
		return false
	}
	previous := n.ProvisionState
	n.ProvisionState = next
	state := machine[next]
	switch {
	case state.stable:
		n.TargetProvisionState = ""
	case target != "":
		n.TargetProvisionState = target
	case state.target != "":
		n.TargetProvisionState = state.target
	case n.TargetProvisionState == next:
		n.TargetProvisionState = ""
	}
	if previous != next {
		n.recordTransition(previous, now)
	}
	return true
}

func (n *Node) recordTransition(previous string, now time.Time) {
	n.ProvisionUpdatedAt = &now
	inspecting := previous == StateInspecting || previous == StateInspectWait
	switch {
	case n.ProvisionState == StateInspecting:
		n.InspectionStartedAt, n.InspectionFinishedAt = &now, nil
	case n.ProvisionState == StateManageable && inspecting:
		n.InspectionStartedAt, n.InspectionFinishedAt = nil, &now
	case n.ProvisionState == StateInspectFailed:
		n.InspectionStartedAt = nil
	}
}

// Clone copies the node so that a caller cannot change the stored one.
func (n *Node) Clone() Node {
	copied := *n
	copied.Interfaces = maps.Clone(n.Interfaces)
	copied.Traits = slices.Clone(n.Traits)
	for _, document := range []*map[string]any{
		&copied.Properties, &copied.DriverInfo, &copied.InstanceInfo, &copied.Extra, &copied.NetworkData,
		&copied.Internal, &copied.RAIDConfig, &copied.TargetRAID,
		&copied.CleanStep, &copied.DeployStep, &copied.ServiceStep,
	} {
		*document = CloneDocument(*document)
	}
	return copied
}

// CloneDocument copies a decoded JSON object and everything in it.
func CloneDocument(document map[string]any) map[string]any {
	if document == nil {
		return nil
	}
	copied := make(map[string]any, len(document))
	for key, value := range document {
		copied[key] = CloneValue(value)
	}
	return copied
}

// CloneValue copies a decoded JSON value.
func CloneValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		return CloneDocument(value)
	case []any:
		copied := make([]any, len(value))
		for i, item := range value {
			copied[i] = CloneValue(item)
		}
		return copied
	default:
		return value
	}
}
