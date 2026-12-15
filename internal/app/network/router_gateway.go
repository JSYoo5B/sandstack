package network

import (
	"errors"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrNetworkNotExternal                  = errors.New("network is not an external network")
	ErrRouterGatewayFixedIPRequiresSubnets = errors.New("IP allocation requires subnets for network")
	ErrRouterGatewayFixedIPSelector        = errors.New("IP allocation requires subnet_id or ip_address")
	ErrRouterGatewayMultipleFixedIPs       = errors.New("external_fixed_ips must be empty or contain one entry")
)

type RouterGatewayFixedIPSubnetError struct {
	NetworkID string
	SubnetID  string
}

func (e *RouterGatewayFixedIPSubnetError) Error() string {
	return "Failed to create port on network " + e.NetworkID +
		", because fixed_ips included invalid subnet " + e.SubnetID
}

type RouterGatewaySubnetNotFoundError struct{ SubnetID string }

func (e *RouterGatewaySubnetNotFoundError) Error() string {
	return ErrSubnetNotFound.Error() + ": " + e.SubnetID
}

func (e *RouterGatewaySubnetNotFoundError) Unwrap() error { return ErrSubnetNotFound }

type RouterGatewaySubnetGatewayIPError struct{ Address netip.Addr }

func (e *RouterGatewaySubnetGatewayIPError) Error() string {
	return "External IP " + e.Address.String() + " is the same as the gateway IP"
}

type NetworkNotFoundError struct{ ID string }

func (e *NetworkNotFoundError) Error() string {
	return ErrNetworkNotFound.Error() + ": " + e.ID
}

func (e *NetworkNotFoundError) Unwrap() error { return ErrNetworkNotFound }

type RouterGatewayFixedIP struct {
	SubnetID string
	Address  netip.Addr
}

type RouterGatewayUpdate struct {
	NetworkID        string
	EnableSNAT       *bool
	ExternalFixedIPs []RouterGatewayFixedIP
}

func (u RouterGatewayUpdate) snat() bool {
	return u.EnableSNAT == nil || *u.EnableSNAT
}

func (s *Service) applyRouterGateway(router *domain.Router, change RouterGatewayUpdate) (func(), error) {
	current := router.Gateway
	if change.NetworkID != "" {
		network, ok := s.networks[change.NetworkID]
		if !ok || !s.visibleNetwork(network, router.ProjectID) {
			return nil, &NetworkNotFoundError{ID: change.NetworkID}
		}
		if !network.External {
			return nil, ErrNetworkNotExternal
		}
		if err := s.checkRouterGatewayFixedIPs(network, change.ExternalFixedIPs); err != nil {
			return nil, err
		}
	}
	if len(change.ExternalFixedIPs) > 1 {
		return nil, ErrRouterGatewayMultipleFixedIPs
	}
	if current != nil && current.NetworkID == change.NetworkID {
		updated := *current
		undo := func() {}
		if len(change.ExternalFixedIPs) == 1 && routerGatewayFixedIPChanged(updated, change.ExternalFixedIPs[0]) {
			var err error
			if undo, err = s.updateRouterGatewayAddress(&updated, change.ExternalFixedIPs[0]); err != nil {
				return nil, err
			}
		}
		updated.EnableSNAT = change.snat()
		router.Gateway = &updated
		return undo, nil
	}

	var removed *domain.Port
	var removedPending bool
	if current != nil {
		if s.routerGatewayServesFloatingIPs(router.ID) {
			return nil, ErrRouterGatewayInUseByFloatingIP
		}
		port := s.ports[current.PortID]
		removed = &port
		_, removedPending = s.portUpdateUnavailable[port.ID]
		s.deletePort(current.PortID)
		router.Gateway = nil
	}
	restore := func() {
		if removed != nil {
			s.ports[removed.ID] = *removed
			if removedPending {
				s.portUpdateUnavailable[removed.ID] = struct{}{}
			}
		}
	}
	if change.NetworkID == "" {
		return restore, nil
	}

	gateway, err := s.createRouterGatewayPort(router.ID, s.networks[change.NetworkID], change.ExternalFixedIPs)
	if err != nil {
		restore()
		router.Gateway = current
		return nil, err
	}
	gateway.EnableSNAT = change.snat()
	router.Gateway = &gateway
	return func() {
		s.deletePort(gateway.PortID)
		restore()
	}, nil
}

func (s *Service) createRouterGatewayPort(
	routerID string, network domain.Network, fixedIPs []RouterGatewayFixedIP,
) (domain.RouterGateway, error) {
	for _, port := range s.ports {
		for _, subnetID := range network.SubnetIDs {
			if err := s.checkRouterSubnetConflict(routerID, s.subnets[subnetID], port); err != nil {
				return domain.RouterGateway{}, err
			}
		}
	}

	var subnet domain.Subnet
	var requested *netip.Addr
	if len(fixedIPs) == 1 {
		var err error
		if subnet, requested, err = s.routerGatewayFixedIPSubnet(network, fixedIPs[0]); err != nil {
			return domain.RouterGateway{}, err
		}
	} else if len(network.SubnetIDs) > 0 {
		subnet = s.subnets[network.SubnetIDs[0]]
	}
	usedMACs := make(map[string]bool)
	usedIPs := make(map[netip.Addr]bool)
	for _, port := range s.ports {
		if port.NetworkID == network.ID {
			usedMACs[port.MACAddress] = true
		}
		if subnet.ID != "" && port.SubnetID == subnet.ID {
			usedIPs[port.FixedIP] = true
		}
	}
	address, err := selectPortAddress(subnet, requested, usedIPs)
	if err != nil {
		return domain.RouterGateway{}, err
	}
	port, err := s.createPort(domain.Port{
		NetworkID:            network.ID,
		DeviceID:             routerID,
		DeviceOwner:          domain.DeviceOwnerRouterGateway,
		SubnetID:             subnet.ID,
		FixedIP:              address,
		PortSecurityDisabled: true,
	}, usedMACs)
	if err != nil {
		return domain.RouterGateway{}, err
	}
	return domain.RouterGateway{
		NetworkID:  network.ID,
		PortID:     port.ID,
		SubnetID:   port.SubnetID,
		Address:    port.FixedIP,
		EnableSNAT: true,
	}, nil
}

func (s *Service) checkRouterGatewayFixedIPs(network domain.Network, fixedIPs []RouterGatewayFixedIP) error {
	for _, fixedIP := range fixedIPs {
		if !fixedIP.Address.IsValid() {
			continue
		}
		for _, id := range network.SubnetIDs {
			if gateway := s.subnets[id].Gateway; gateway.IsValid() && gateway == fixedIP.Address {
				return &RouterGatewaySubnetGatewayIPError{Address: fixedIP.Address}
			}
		}
	}
	return nil
}

func routerGatewayFixedIPChanged(current domain.RouterGateway, fixedIP RouterGatewayFixedIP) bool {
	var subnetID string
	var address netip.Addr
	if current.Address.IsValid() {
		subnetID, address = current.SubnetID, current.Address
	}
	return fixedIP.SubnetID != subnetID || fixedIP.Address != address
}

func (s *Service) routerGatewayFixedIPSubnet(
	network domain.Network, fixedIP RouterGatewayFixedIP,
) (domain.Subnet, *netip.Addr, error) {
	if len(network.SubnetIDs) == 0 {
		return domain.Subnet{}, nil, ErrRouterGatewayFixedIPRequiresSubnets
	}
	var requested *netip.Addr
	if fixedIP.Address.IsValid() {
		requested = &fixedIP.Address
	}
	if fixedIP.SubnetID != "" {
		if !slices.Contains(network.SubnetIDs, fixedIP.SubnetID) {
			if _, ok := s.subnets[fixedIP.SubnetID]; !ok {
				return domain.Subnet{}, nil, &RouterGatewaySubnetNotFoundError{SubnetID: fixedIP.SubnetID}
			}
			return domain.Subnet{}, nil, &RouterGatewayFixedIPSubnetError{
				NetworkID: network.ID, SubnetID: fixedIP.SubnetID,
			}
		}
		subnet := s.subnets[fixedIP.SubnetID]
		if requested != nil && !isUsableIPv4(subnet, *requested) {
			return domain.Subnet{}, nil, &PortInvalidIPForSubnetError{Address: *requested}
		}
		return subnet, requested, nil
	}
	if requested == nil {
		return domain.Subnet{}, nil, ErrRouterGatewayFixedIPSelector
	}
	for _, id := range network.SubnetIDs {
		if subnet := s.subnets[id]; isUsableIPv4(subnet, *requested) {
			return subnet, requested, nil
		}
	}
	return domain.Subnet{}, nil, &PortInvalidIPForNetworkError{Address: *requested}
}

func (s *Service) updateRouterGatewayAddress(gateway *domain.RouterGateway, fixedIP RouterGatewayFixedIP) (func(), error) {
	original := clonePort(s.ports[gateway.PortID])
	subnet, requested, err := s.routerGatewayFixedIPSubnet(s.networks[gateway.NetworkID], fixedIP)
	if err != nil {
		return nil, err
	}
	address := original.FixedIP
	if requested != nil || subnet.ID != original.SubnetID || !address.IsValid() {
		used := make(map[netip.Addr]bool)
		for _, port := range s.ports {
			if port.ID != original.ID && port.SubnetID == subnet.ID {
				used[port.FixedIP] = true
			}
		}
		if address, err = selectPortAddress(subnet, requested, used); err != nil {
			return nil, err
		}
	}
	port := clonePort(original)
	port.SubnetID = subnet.ID
	port.FixedIP = address
	s.reviseIfChanged(original, port, &port.StandardAttributes)
	s.ports[port.ID] = port
	gateway.SubnetID = subnet.ID
	gateway.Address = address
	return func() { s.ports[original.ID] = original }, nil
}

func (s *Service) routerPortSubnets(routerID string, port domain.Port) []domain.Subnet {
	if port.DeviceID != routerID {
		return nil
	}
	switch port.DeviceOwner {
	case domain.DeviceOwnerRouterInterface:
		return []domain.Subnet{s.subnets[port.SubnetID]}
	case domain.DeviceOwnerRouterGateway:
		subnets := make([]domain.Subnet, 0, len(s.networks[port.NetworkID].SubnetIDs))
		for _, id := range s.networks[port.NetworkID].SubnetIDs {
			subnets = append(subnets, s.subnets[id])
		}
		return subnets
	}
	return nil
}

func cloneGateway(gateway *domain.RouterGateway) *domain.RouterGateway {
	if gateway == nil {
		return nil
	}
	copied := *gateway
	return &copied
}
