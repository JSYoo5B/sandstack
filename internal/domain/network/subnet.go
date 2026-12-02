package network

import "net/netip"

type Subnet struct {
	ID              string
	NetworkID       string
	ProjectID       string
	Name            string
	Description     string
	CIDR            netip.Prefix
	EnableDHCP      bool
	DNSNameservers  []netip.Addr
	HostRoutes      []SubnetHostRoute
	Gateway         netip.Addr
	AllocationPools []AllocationPool
	Tags            []string
}

type AllocationPool struct {
	Start netip.Addr
	End   netip.Addr
}

type SubnetHostRoute struct {
	Destination netip.Prefix
	NextHop     netip.Addr
}
