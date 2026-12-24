package network

import (
	"errors"
	"net/netip"
)

var (
	ErrPortIPExhausted        = errors.New("port subnet allocation pool is exhausted")
	ErrPortIPAlreadyAllocated = errors.New("port address is already allocated on the subnet")
)

const (
	DeviceOwnerRouterInterface = "network:router_interface"
	DeviceOwnerRouterGateway   = "network:router_gateway"
	DeviceOwnerCompute         = "compute:nova"
	DeviceOwnerSubPort         = "trunk:subport"
)

type Port struct {
	StandardAttributes
	ID                   string
	NetworkID            string
	ProjectID            string
	Name                 string
	Description          string
	MACAddress           string
	DeviceID             string
	DeviceOwner          string
	SubnetID             string
	FixedIP              netip.Addr
	ExtraFixedIPs        []FixedIP
	AdminDown            bool
	SecurityGroups       []string
	PortSecurityDisabled bool
	AllowedAddressPairs  []AddressPair
	Tags                 []string
	ExtraDHCPOptions     []ExtraDHCPOption
	Binding              PortBinding
	InactiveBindings     []PortBinding
	ActiveBindingDeleted bool
	TrunkWired           bool
	RouterID             string
	RouterPortType       string
	QoSPolicyID          string
	IPAllocation         string
}

func (p Port) Status() string {
	if p.DeviceOwner == DeviceOwnerFloatingIP {
		return "N/A"
	}
	wired := p.Plugged() || p.TrunkWired
	if wired && !p.AdminDown {
		return "ACTIVE"
	}
	return "DOWN"
}

// Plugged reports whether a server or router holds the port. OVN brings router
// interface ports up without binding them to a host.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1555-L1570
func (p Port) Plugged() bool {
	switch p.DeviceOwner {
	case DeviceOwnerRouterInterface:
		return p.DeviceID != "" && p.RouterPortType == DeviceOwnerRouterInterface
	case DeviceOwnerCompute, DeviceOwnerRouterGateway:
		return p.DeviceID != "" && p.Binding.VIFType() == VIFTypeOVS
	}
	return false
}

type AddressPair struct {
	IPAddress  string
	MACAddress string
}

// DeviceInterface describes a port as the device it is bound to reports it.
type DeviceInterface struct {
	Port               Port
	NetworkName        string
	FloatingAddresses  []netip.Addr
	SecurityGroupNames []string
}

// ExtraDHCPOption is stored independently for each case-sensitive name/version.
type ExtraDHCPOption struct {
	Name      string
	Value     string
	IPVersion int
}
