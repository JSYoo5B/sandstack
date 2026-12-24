package network

import "net/netip"

type Subnet struct {
	StandardAttributes
	ID              string
	NetworkID       string
	ProjectID       string
	External        bool
	Name            string
	Description     string
	CIDR            netip.Prefix
	SubnetPoolID    string
	SegmentID       string
	EnableDHCP      bool
	DNSNameservers  []netip.Addr
	HostRoutes      []SubnetHostRoute
	Gateway         netip.Addr
	AllocationPools []AllocationPool
	Tags            []string

	ServiceTypes      []string
	DNSPublishFixedIP bool
	IPv6AddressMode   string
	IPv6RAMode        string
}

const (
	IPv6ModeSLAAC           = "slaac"
	IPv6ModeDHCPv6Stateful  = "dhcpv6-stateful"
	IPv6ModeDHCPv6Stateless = "dhcpv6-stateless"
)

// PrefixDelegationPoolID stands for a subnet pool on subnets that take their
// prefix from IPv6 prefix delegation.
const PrefixDelegationPoolID = "prefix_delegation"

type AllocationPool struct {
	Start netip.Addr
	End   netip.Addr
}

type SubnetHostRoute struct {
	Destination netip.Prefix
	NextHop     netip.Addr
}
