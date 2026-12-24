// Package loadbalancer holds Octavia's resources and the rules that need no
// request, storage, or other service.
package loadbalancer

type ProvisioningStatus string

const (
	ProvisioningActive ProvisioningStatus = "ACTIVE"
	ProvisioningError  ProvisioningStatus = "ERROR"
	ProvisioningCreate ProvisioningStatus = "PENDING_CREATE"
	ProvisioningUpdate ProvisioningStatus = "PENDING_UPDATE"
	ProvisioningDelete ProvisioningStatus = "PENDING_DELETE"
)

// Mutable reports whether a new change may start on the resource.
func (s ProvisioningStatus) Mutable() bool { return s == ProvisioningActive }

// Deletable reports whether the resource may be deleted or failed over.
func (s ProvisioningStatus) Deletable() bool {
	return s == ProvisioningActive || s == ProvisioningError
}

type OperatingStatus string

const (
	OperatingOnline    OperatingStatus = "ONLINE"
	OperatingOffline   OperatingStatus = "OFFLINE"
	OperatingDegraded  OperatingStatus = "DEGRADED"
	OperatingDraining  OperatingStatus = "DRAINING"
	OperatingError     OperatingStatus = "ERROR"
	OperatingNoMonitor OperatingStatus = "NO_MONITOR"
)
