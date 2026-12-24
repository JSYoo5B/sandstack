package network

import "net/netip"

type Router struct {
	StandardAttributes
	ID                    string
	ProjectID             string
	Name                  string
	Description           string
	AdminStateUp          bool
	Routes                []RouterRoute
	Gateway               *RouterGateway
	Tags                  []string
	AvailabilityZoneHints []string
	GatewayQoSPolicyID    string
	FlavorID              *string
	ExtraGateways         []RouterGateway
	DefaultRouteBFD       bool
	DefaultRouteECMP      bool
	HAVRID                int
}

type RouterGateway struct {
	NetworkID     string
	PortID        string
	SubnetID      string
	Address       netip.Addr
	ExtraFixedIPs []FixedIP
	EnableSNAT    bool
}

func (g RouterGateway) FixedIPs() []FixedIP {
	return Port{SubnetID: g.SubnetID, FixedIP: g.Address, ExtraFixedIPs: g.ExtraFixedIPs}.FixedIPs()
}

type RouterRoute struct {
	Destination netip.Prefix
	NextHop     netip.Addr
}
