// Package baremetal holds the state of the emulated Bare Metal service.
package baremetal

import "slices"

// Provision states.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/states.py
const (
	StateEnroll         = "enroll"
	StateVerifying      = "verifying"
	StateManageable     = "manageable"
	StateAvailable      = "available"
	StateActive         = "active"
	StateDeploying      = "deploying"
	StateDeployWait     = "wait call-back"
	StateDeployFailed   = "deploy failed"
	StateDeployHold     = "deploy hold"
	StateCleaning       = "cleaning"
	StateCleanWait      = "clean wait"
	StateCleanFailed    = "clean failed"
	StateCleanHold      = "clean hold"
	StateDeleting       = "deleting"
	StateError          = "error"
	StateInspecting     = "inspecting"
	StateInspectWait    = "inspect wait"
	StateInspectFailed  = "inspect failed"
	StateAdopting       = "adopting"
	StateAdoptFailed    = "adopt failed"
	StateRescue         = "rescue"
	StateRescuing       = "rescuing"
	StateRescueWait     = "rescue wait"
	StateRescueFailed   = "rescue failed"
	StateUnrescuing     = "unrescuing"
	StateUnrescueFailed = "unrescue failed"
	StateServicing      = "servicing"
	StateServiceWait    = "service wait"
	StateServiceFailed  = "service failed"
	StateServiceHold    = "service hold"
)

// Power states and the targets that a power request accepts.
const (
	PowerOn      = "power on"
	PowerOff     = "power off"
	Reboot       = "rebooting"
	SoftReboot   = "soft rebooting"
	SoftPowerOff = "soft power off"
)

type provisionState struct {
	target string
	stable bool
	events map[string]string
}

// machine is the provision state machine of Ironic.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/states.py
var machine = map[string]provisionState{
	StateEnroll: {stable: true, events: map[string]string{"manage": StateVerifying}},
	StateVerifying: {target: StateManageable, events: map[string]string{
		"done": StateManageable, "fail": StateEnroll,
	}},
	StateManageable: {stable: true, events: map[string]string{
		"provide": StateCleaning, "clean": StateCleaning,
		"inspect": StateInspecting, "adopt": StateAdopting,
	}},
	StateAvailable: {stable: true, events: map[string]string{
		"deploy": StateDeploying, "manage": StateManageable,
	}},
	StateActive: {stable: true, events: map[string]string{
		"rebuild": StateDeploying, "delete": StateDeleting,
		"rescue": StateRescuing, "service": StateServicing,
	}},
	StateDeploying: {target: StateActive, events: map[string]string{
		"done": StateActive, "fail": StateDeployFailed,
		"wait": StateDeployWait, "hold": StateDeployHold,
	}},
	StateDeployWait: {target: StateActive, events: map[string]string{
		"hold": StateDeployHold, "resume": StateDeploying,
		"fail": StateDeployFailed, "abort": StateDeployFailed, "delete": StateDeleting,
	}},
	StateDeployFailed: {target: StateActive, events: map[string]string{
		"rebuild": StateDeploying, "deploy": StateDeploying, "delete": StateDeleting,
	}},
	StateDeployHold: {target: StateActive, events: map[string]string{
		"unhold": StateDeployWait, "abort": StateDeployFailed,
	}},
	StateCleaning: {target: StateAvailable, events: map[string]string{
		"done": StateAvailable, "manage": StateManageable, "fail": StateCleanFailed,
		"wait": StateCleanWait, "hold": StateCleanHold,
	}},
	StateCleanWait: {target: StateAvailable, events: map[string]string{
		"hold": StateCleanHold, "resume": StateCleaning,
		"fail": StateCleanFailed, "abort": StateCleanFailed,
	}},
	StateCleanFailed: {target: StateAvailable, events: map[string]string{"manage": StateManageable}},
	StateCleanHold: {target: StateAvailable, events: map[string]string{
		"unhold": StateCleanWait, "abort": StateCleanFailed,
	}},
	StateDeleting: {target: StateAvailable, events: map[string]string{
		"clean": StateCleaning, "fail": StateError,
	}},
	StateError: {stable: true, events: map[string]string{
		"rebuild": StateDeploying, "delete": StateDeleting,
	}},
	StateInspecting: {target: StateManageable, events: map[string]string{
		"done": StateManageable, "fail": StateInspectFailed, "wait": StateInspectWait,
	}},
	StateInspectWait: {target: StateManageable, events: map[string]string{
		"done": StateManageable, "resume": StateInspecting,
		"fail": StateInspectFailed, "abort": StateInspectFailed,
	}},
	StateInspectFailed: {target: StateManageable, events: map[string]string{
		"manage": StateManageable, "inspect": StateInspecting,
	}},
	StateAdopting: {target: StateActive, events: map[string]string{
		"done": StateActive, "fail": StateAdoptFailed,
	}},
	StateAdoptFailed: {target: StateActive, events: map[string]string{
		"adopt": StateAdopting, "manage": StateManageable,
	}},
	StateRescue: {stable: true, events: map[string]string{
		"rescue": StateRescuing, "unrescue": StateUnrescuing, "delete": StateDeleting,
	}},
	StateRescuing: {target: StateRescue, events: map[string]string{
		"done": StateRescue, "wait": StateRescueWait, "fail": StateRescueFailed,
	}},
	StateRescueWait: {target: StateRescue, events: map[string]string{
		"resume": StateRescuing, "fail": StateRescueFailed,
		"abort": StateRescueFailed, "delete": StateDeleting,
	}},
	StateRescueFailed: {target: StateRescue, events: map[string]string{
		"rescue": StateRescuing, "unrescue": StateUnrescuing, "delete": StateDeleting,
	}},
	StateUnrescuing: {target: StateActive, events: map[string]string{
		"done": StateActive, "fail": StateUnrescueFailed,
	}},
	StateUnrescueFailed: {target: StateActive, events: map[string]string{
		"rescue": StateRescuing, "unrescue": StateUnrescuing, "delete": StateDeleting,
	}},
	StateServicing: {target: StateActive, events: map[string]string{
		"done": StateActive, "fail": StateServiceFailed,
		"wait": StateServiceWait, "hold": StateServiceHold,
	}},
	StateServiceWait: {target: StateActive, events: map[string]string{
		"hold": StateServiceHold, "resume": StateServicing, "fail": StateServiceFailed,
		"abort": StateServiceFailed, "delete": StateDeleting,
	}},
	StateServiceFailed: {target: StateActive, events: map[string]string{
		"service": StateServicing, "rescue": StateRescuing, "wait": StateServiceWait,
		"hold": StateServiceHold, "delete": StateDeleting, "abort": StateActive,
	}},
	StateServiceHold: {target: StateActive, events: map[string]string{
		"service": StateServicing, "unhold": StateServiceWait,
		"fail": StateServiceFailed, "abort": StateServiceFailed,
	}},
}

var (
	updateAllowedStates = []string{
		StateDeployFailed, StateInspecting, StateInspectFailed, StateInspectWait,
		StateCleanFailed, StateError, StateVerifying, StateAdoptFailed,
		StateRescueFailed, StateUnrescueFailed, "service", StateServiceHold, StateServiceFailed,
	}
	// DeleteAllowedStates are the states outside maintenance in which a node
	// can be removed.
	DeleteAllowedStates = []string{StateManageable, StateEnroll, StateAdoptFailed, StateAvailable}
	// InterfaceUpdateStates are those in which hardware interfaces can change.
	InterfaceUpdateStates = []string{
		StateEnroll, StateInspecting, StateInspectWait, StateManageable, StateAvailable,
	}
)

// KnownState reports whether a state exists in the machine.
func KnownState(state string) bool {
	_, ok := machine[state]
	return ok
}

// EventForVerb maps a requested provision target to the event it raises.
func EventForVerb(verb string) (string, bool) {
	switch verb {
	case "active", "deploy":
		return "deploy", true
	case "deleted", "undeploy":
		return "delete", true
	case "manage", "provide", "inspect", "abort", "clean", "adopt", "rescue", "unrescue",
		"rebuild", "unhold", "service":
		return verb, true
	default:
		return "", false
	}
}

// Accepts reports whether the node's current state has a transition for an event.
func (n *Node) Accepts(event string) bool {
	_, ok := machine[n.ProvisionState].events[event]
	return ok
}

// InTransition reports whether a pending target blocks an update.
func (n *Node) InTransition() bool {
	return n.TargetProvisionState != "" && !slices.Contains(updateAllowedStates, n.ProvisionState)
}

// IsUnstable reports whether a state changes without a request.
func IsUnstable(state string) bool {
	return slices.Contains([]string{
		StateDeploying, StateDeployWait, StateCleaning, StateCleanWait, StateVerifying, StateDeleting,
		StateInspecting, StateInspectWait, StateAdopting, StateRescuing, StateRescueWait, StateUnrescuing,
		StateServicing, StateServiceWait,
	}, state)
}
