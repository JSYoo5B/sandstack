package network

import (
	"errors"
	"maps"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrNetworkNotExternal = errors.New("network is not an external network")
)

type RouterGatewaySubnetGatewayIPError struct{ Address netip.Addr }

func (e *RouterGatewaySubnetGatewayIPError) Error() string {
	return "External IP " + e.Address.String() + " is the same as the gateway IP"
}

type NetworkNotFoundError struct{ ID string }

func (e *NetworkNotFoundError) Error() string {
	return ErrNetworkNotFound.Error() + ": " + e.ID
}

func (e *NetworkNotFoundError) Unwrap() error { return ErrNetworkNotFound }

type RouterGatewayUpdate struct {
	NetworkID        string
	EnableSNAT       *bool
	ExternalFixedIPs []FixedIPRequest
	QoS              *QoSAttachment
	NetworkMissing   bool
	// AllNetworks lets the caller use a network that the router's project cannot see.
	AllNetworks bool
}

func (u RouterGatewayUpdate) snat() bool {
	return u.EnableSNAT == nil || *u.EnableSNAT
}

// validateRouterGateway checks the network of a gateway, then the routes that
// must stay reachable through the interfaces and the new gateway network.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L413-L455
func (s *Service) validateRouterGateway(router domain.Router, change RouterGatewayUpdate) error {
	var network domain.Network
	if change.NetworkID != "" {
		var ok bool
		network, ok = s.networks[change.NetworkID]
		if !ok || !change.AllNetworks && !s.visibleNetwork(network, router.ProjectID) {
			return &NetworkNotFoundError{ID: change.NetworkID}
		}
		if !network.External {
			return refuseRouter(ErrNetworkNotExternal,
				"Bad router request: Network %s is not an external network.", network.ID)
		}
		if err := s.checkRouterGatewayFixedIPs(network, change.ExternalFixedIPs); err != nil {
			return err
		}
	}
	return s.validateRouterGatewayRoutes(router, network)
}

func (s *Service) applyRouterGateway(router *domain.Router, change RouterGatewayUpdate) (func(), error) {
	current := router.Gateway
	if err := s.validateRouterGateway(*router, change); err != nil {
		return nil, err
	}
	qosPolicyID, err := s.routerGatewayQoS(router.GatewayQoSPolicyID, change)
	if err != nil {
		return nil, err
	}
	previousQoS := router.GatewayQoSPolicyID
	if current != nil && current.NetworkID == change.NetworkID {
		updated := *cloneGateway(current)
		undo := func() {}
		if routerGatewayFixedIPsChanged(updated, change.ExternalFixedIPs) {
			var err error
			if undo, err = s.updateRouterGatewayAddresses(&updated, change.ExternalFixedIPs); err != nil {
				return nil, err
			}
		}
		updated.EnableSNAT = change.snat()
		router.Gateway = &updated
		router.GatewayQoSPolicyID = qosPolicyID
		return func() {
			undo()
			router.GatewayQoSPolicyID = previousQoS
		}, nil
	}

	var removed *domain.Port
	var removedPending bool
	if current != nil {
		if s.routerGatewayServesFloatingIPs(router.ID) {
			return nil, gatewayInUseByFloatingIP(router.ID, current.NetworkID)
		}
		port := s.ports[current.PortID]
		removed = &port
		_, removedPending = s.portUpdateUnavailable[port.ID]
		s.deletePort(current.PortID)
		router.Gateway = nil
	}
	restore := func() {
		router.GatewayQoSPolicyID = previousQoS
		if removed != nil {
			s.ports[removed.ID] = *removed
			if removedPending {
				s.portUpdateUnavailable[removed.ID] = struct{}{}
			}
		}
	}
	router.GatewayQoSPolicyID = qosPolicyID
	if change.NetworkID == "" {
		if len(router.ExtraGateways) > 0 {
			promoted := router.ExtraGateways[0]
			promoted.EnableSNAT = true
			router.Gateway, router.ExtraGateways = &promoted, slices.Clone(router.ExtraGateways[1:])
		}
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
	routerID string, network domain.Network, fixedIPs []FixedIPRequest,
) (domain.RouterGateway, error) {
	subnets := make([]domain.Subnet, len(network.SubnetIDs))
	for i, subnetID := range network.SubnetIDs {
		subnets[i] = s.subnets[subnetID]
	}
	if err := s.checkGatewaySubnetConflicts(routerID, subnets); err != nil {
		return domain.RouterGateway{}, err
	}

	addresses, err := s.routerGatewayPortAddresses(network, fixedIPs)
	if err != nil {
		return domain.RouterGateway{}, err
	}
	usedMACs := make(map[string]bool)
	for _, port := range s.ports {
		if port.NetworkID == network.ID {
			usedMACs[port.MACAddress] = true
		}
	}
	prepared := domain.Port{
		NetworkID:            network.ID,
		DeviceID:             routerID,
		DeviceOwner:          domain.DeviceOwnerRouterGateway,
		Binding:              domain.PortBinding{Host: domain.BindingHost},
		RouterID:             routerID,
		RouterPortType:       domain.DeviceOwnerRouterGateway,
		PortSecurityDisabled: true,
	}
	prepared.SetFixedIPs(addresses)
	port, err := s.createPort(prepared, usedMACs)
	if err != nil {
		return domain.RouterGateway{}, err
	}
	gateway := domain.RouterGateway{NetworkID: network.ID, PortID: port.ID, EnableSNAT: true}
	setRouterGatewayAddresses(&gateway, port)
	return gateway, nil
}

func (s *Service) routerGatewayPortAddresses(
	network domain.Network, fixedIPs []FixedIPRequest,
) ([]domain.FixedIP, error) {
	network, _, err := s.candidateSubnetsLocked(
		network, domain.DeviceOwnerRouterGateway, "", fixedIPs, len(fixedIPs) > 0)
	if err != nil {
		return nil, err
	}
	if len(fixedIPs) > 0 {
		return s.allocatePortFixedIPs(network, "", "", "", nil, fixedIPs)
	}
	return s.automaticPortFixedIPs(network)
}

func setRouterGatewayAddresses(gateway *domain.RouterGateway, port domain.Port) {
	gateway.SubnetID, gateway.Address = port.SubnetID, port.FixedIP
	gateway.ExtraFixedIPs = slices.Clone(port.ExtraFixedIPs)
}

func (s *Service) followRouterGatewayPort(port domain.Port) {
	router, found := s.routers[port.RouterID]
	if !found {
		return
	}
	if router.Gateway != nil && router.Gateway.PortID == port.ID {
		gateway := *router.Gateway
		setRouterGatewayAddresses(&gateway, port)
		router.Gateway = &gateway
	}
	router.ExtraGateways = slices.Clone(router.ExtraGateways)
	for i := range router.ExtraGateways {
		if router.ExtraGateways[i].PortID == port.ID {
			setRouterGatewayAddresses(&router.ExtraGateways[i], port)
		}
	}
	s.routers[router.ID] = router
}

func (s *Service) checkRouterGatewayFixedIPs(network domain.Network, fixedIPs []FixedIPRequest) error {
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

func routerGatewayFixedIPsChanged(current domain.RouterGateway, fixedIPs []FixedIPRequest) bool {
	if len(fixedIPs) == 0 {
		return false
	}
	currentSubnets, currentAddresses := make(map[string]bool), make(map[netip.Addr]bool)
	for _, fixedIP := range current.FixedIPs() {
		currentSubnets[fixedIP.SubnetID] = true
		currentAddresses[fixedIP.Address] = true
	}
	requestedSubnets, requestedAddresses := make(map[string]bool), make(map[netip.Addr]bool)
	for _, fixedIP := range fixedIPs {
		if fixedIP.SubnetID != "" {
			requestedSubnets[fixedIP.SubnetID] = true
		}
		if fixedIP.Address.IsValid() {
			requestedAddresses[fixedIP.Address] = true
		}
	}
	return !maps.Equal(currentSubnets, requestedSubnets) || !maps.Equal(currentAddresses, requestedAddresses)
}

func (s *Service) updateRouterGatewayAddresses(
	gateway *domain.RouterGateway, fixedIPs []FixedIPRequest,
) (func(), error) {
	original := clonePort(s.ports[gateway.PortID])
	network, _, err := s.candidateSubnetsLocked(
		s.networks[gateway.NetworkID], domain.DeviceOwnerRouterGateway, "", fixedIPs, true)
	if err != nil {
		return nil, err
	}
	addresses, err := s.allocatePortFixedIPs(network, "", original.ID, "", original.FixedIPs(), fixedIPs)
	if err != nil {
		return nil, err
	}
	port := clonePort(original)
	port.SetFixedIPs(addresses)
	s.reviseIfChanged(original, port, &port.StandardAttributes)
	s.ports[port.ID] = port
	setRouterGatewayAddresses(gateway, port)
	return func() { s.ports[original.ID] = original }, nil
}

func (s *Service) routerPortSubnets(routerID string, port domain.Port) []domain.Subnet {
	if port.RouterID != routerID {
		return nil
	}
	var subnets []domain.Subnet
	if port.DeviceOwner == domain.DeviceOwnerRouterGateway {
		for _, id := range s.networks[port.NetworkID].SubnetIDs {
			subnets = append(subnets, s.subnets[id])
		}
		return subnets
	}
	for _, fixedIP := range port.FixedIPs() {
		subnets = append(subnets, s.subnets[fixedIP.SubnetID])
	}
	return subnets
}

func cloneGateway(gateway *domain.RouterGateway) *domain.RouterGateway {
	if gateway == nil {
		return nil
	}
	copied := *gateway
	copied.ExtraFixedIPs = slices.Clone(gateway.ExtraFixedIPs)
	return &copied
}
