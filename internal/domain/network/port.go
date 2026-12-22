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
	// TrunkWired marks a subport that the trunk of a plugged parent wired.
	TrunkWired bool
}

func (p Port) Status() string {
	wired := (p.Plugged() || p.TrunkWired && p.Binding.VIFType() == VIFTypeOVS) && !p.AdminDown
	if wired || p.DeviceOwner == DeviceOwnerRouterInterface {
		return "ACTIVE"
	}
	return "DOWN"
}

// Plugged reports whether a server holds the port on the compute host.
func (p Port) Plugged() bool {
	return p.DeviceOwner == DeviceOwnerCompute && p.DeviceID != "" && p.Binding.VIFType() == VIFTypeOVS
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
