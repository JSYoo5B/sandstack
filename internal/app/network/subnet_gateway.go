package network

import (
	"errors"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrSubnetGateway = errors.New("the gateway must be an address other than the subnet network or broadcast address")
var ErrSubnetGatewayOverflow = errors.New("default gateway exceeds the address range")
var ErrSubnetGatewayAttached = errors.New("the existing gateway IP is assigned to a router interface")

type SubnetGatewayAttachedError struct {
	Gateway netip.Addr
	PortID  string
}

func (e *SubnetGatewayAttachedError) Error() string {
	return "Current gateway ip " + e.Gateway.String() + " already in use by port " + e.PortID + ". Unable to update."
}

func (e *SubnetGatewayAttachedError) Unwrap() error { return ErrSubnetGatewayAttached }

type SubnetGatewayError struct {
	Gateway netip.Addr
	CIDR    netip.Prefix
}

func (e *SubnetGatewayError) Error() string { return ErrSubnetGateway.Error() }
func (e *SubnetGatewayError) Unwrap() error { return ErrSubnetGateway }

type SubnetGatewayIPAMError struct {
	Gateway netip.Addr
	CIDR    netip.Prefix
}

func (e *SubnetGatewayIPAMError) Error() string {
	return "Gateway IP " + e.Gateway.String() + " cannot be the network or broadcast IP address " + e.CIDR.String()
}

func (e *SubnetGatewayIPAMError) Unwrap() error { return ErrSubnetGateway }

func subnetGateway(prefix netip.Prefix, requested *netip.Addr) (netip.Addr, error) {
	gateway := prefix.Addr()
	if gateway.Is4() {
		gateway = gateway.Next()
	}
	if requested != nil {
		gateway = *requested
		if !gateway.IsValid() {
			return netip.Addr{}, nil
		}
	}
	if requested == nil && !gateway.IsValid() {
		return netip.Addr{}, ErrSubnetGatewayOverflow
	}
	if gateway.Is4() != prefix.Addr().Is4() {
		return netip.Addr{}, ErrSubnetGateway
	}
	if gateway.Is4() && prefix.Contains(gateway) && (gateway == prefix.Addr() || gateway == lastAddress(prefix)) {
		if requested == nil {
			return netip.Addr{}, &SubnetGatewayIPAMError{Gateway: gateway, CIDR: prefix}
		}
		return netip.Addr{}, &SubnetGatewayError{Gateway: gateway, CIDR: prefix}
	}
	return gateway, nil
}

// validateSubnetGatewayChange checks the address and router attachment with the service write lock held.
func (s *Service) validateSubnetGatewayChange(subnet domain.Subnet, requested *netip.Addr) (netip.Addr, error) {
	gateway, err := subnetGateway(subnet.CIDR, requested)
	if err != nil || gateway == subnet.Gateway {
		return gateway, err
	}
	if subnet.Gateway.IsValid() && !isDelegatedSubnet(subnet) {
		for _, port := range s.ports {
			if port.RouterID != "" && slices.ContainsFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool {
				return fixedIP.SubnetID == subnet.ID && fixedIP.Address == subnet.Gateway
			}) {
				return netip.Addr{}, &SubnetGatewayAttachedError{Gateway: subnet.Gateway, PortID: port.ID}
			}
		}
	}
	return gateway, nil
}
