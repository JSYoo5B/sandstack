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
	EnableDHCP      bool
	DNSNameservers  []netip.Addr
	HostRoutes      []SubnetHostRoute
	Gateway         netip.Addr
	AllocationPools []AllocationPool
	Tags            []string

	ServiceTypes      []string
	DNSPublishFixedIP bool
}

type AllocationPool struct {
	Start netip.Addr
	End   netip.Addr
}

type SubnetHostRoute struct {
	Destination netip.Prefix
	NextHop     netip.Addr
}
