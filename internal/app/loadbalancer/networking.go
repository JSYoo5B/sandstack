package loadbalancer

import (
	"errors"
	"net/netip"
)

// Networking is what load balancers need from the Networking service. Lookups
// report false for a resource the viewer cannot see.
type Networking interface {
	Network(viewer Viewer, id string) (Network, bool)
	Subnet(viewer Viewer, id string) (Subnet, bool)
	Port(viewer Viewer, id string) (Port, bool)
	HasSecurityGroup(viewer Viewer, id string) bool
	HasQoSPolicy(viewer Viewer, id string) bool
	CreateVIPPort(request VIPPortRequest) (Port, error)
	UpdateVIPPort(projectID, portID string, change VIPPortChange) error
	// DeletePort also succeeds for a port that is already gone.
	DeletePort(projectID, portID string) error
}

// Viewer is whose view of Networking a lookup uses.
type Viewer struct {
	ProjectID string
	Admin     bool
}

type Network struct {
	ID                   string
	PortSecurityDisabled bool
	// Subnets keeps the order Networking lists them in.
	Subnets []Subnet
}

type Subnet struct {
	ID            string
	NetworkID     string
	CIDR          netip.Prefix
	FreeAddresses int
}

type Port struct {
	ID          string
	NetworkID   string
	ProjectID   string
	DeviceID    string
	DeviceOwner string
	QoSPolicyID string
	FixedIPs    []FixedIP
}

// FixedIP is one address of a port. An empty address in a request asks for any
// address of the subnet.
type FixedIP struct {
	SubnetID string
	Address  string
}

type VIPPortRequest struct {
	ProjectID        string
	NetworkID        string
	Name             string
	DeviceID         string
	DeviceOwner      string
	QoSPolicyID      string
	SecurityGroupIDs []string
	FixedIPs         []FixedIP
}

type VIPPortChange struct {
	QoSPolicyID      *string
	SecurityGroupIDs *[]string
}

// ErrVIPConflict marks a port that Networking refused with a conflict.
var ErrVIPConflict = errors.New("the VIP port conflicts with existing resources")
