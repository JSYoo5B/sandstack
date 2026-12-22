package network

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrPortInUse                     = errors.New("port is already bound to a device")
	ErrRouterPortNoFixedIP           = errors.New("router interface port requires a fixed IPv4 address")
	ErrRouterInterfacePortNotFound   = errors.New("router interface for port not found")
	ErrRouterInterfaceSubnetMismatch = errors.New("port is not on the specified subnet")
	ErrRouterPortMultipleIPv4        = errors.New("Cannot have multiple IPv4 subnets on router port")
)

func (s *Service) AddRouterInterfaceByPort(projectID, routerID, portID string) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ownsRouter(projectID, routerID) {
		return domain.Port{}, ErrRouterNotFound
	}
	port, ok := s.ports[portID]
	if !ok || port.ProjectID != projectID {
		return domain.Port{}, ErrPortNotFound
	}
	if port.DeviceID != "" || port.DeviceOwner != "" || port.RouterID != "" && port.RouterID != routerID {
		return domain.Port{}, ErrPortInUse
	}
	subnet, ok := s.subnets[port.SubnetID]
	if !ok || subnet.ProjectID != projectID || subnet.NetworkID != port.NetworkID ||
		!port.FixedIP.Is4() || !subnet.CIDR.Contains(port.FixedIP) {
		return domain.Port{}, ErrRouterPortNoFixedIP
	}
	for _, fixedIP := range port.FixedIPs() {
		for _, existing := range s.ports {
			if err := s.checkRouterSubnetConflict(routerID, s.subnets[fixedIP.SubnetID], existing); err != nil {
				return domain.Port{}, err
			}
		}
	}
	if len(port.FixedIPs()) > 1 {
		return domain.Port{}, ErrRouterPortMultipleIPv4
	}
	port.DeviceID = routerID
	port.DeviceOwner = domain.DeviceOwnerRouterInterface
	port.Binding.Host = domain.BindingHost
	port.RouterID = routerID
	port.RouterPortType = domain.DeviceOwnerRouterInterface
	s.revise(&port.StandardAttributes)
	s.revise(&port.StandardAttributes)
	s.ports[portID] = port
	s.replugTrunk(portID)
	s.reviseRouter(routerID)
	return clonePort(port), nil
}

func (s *Service) RemoveRouterInterfaceByPort(projectID, routerID, portID, subnetID string) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ownsRouter(projectID, routerID) {
		return domain.Port{}, ErrRouterNotFound
	}
	port, ok := s.ports[portID]
	if !ok || port.ProjectID != projectID || !removableRouterInterface(port, routerID) {
		return domain.Port{}, ErrRouterInterfacePortNotFound
	}
	if subnetID != "" && !port.UsesSubnet(subnetID) {
		return domain.Port{}, ErrRouterInterfaceSubnetMismatch
	}
	for _, fixedIP := range port.FixedIPs() {
		if err := s.checkRouterInterfaceUnused(routerID, fixedIP.SubnetID); err != nil {
			return domain.Port{}, err
		}
	}
	if err := s.trunkPortDeletion(portID); err != nil {
		return domain.Port{}, err
	}
	s.deletePort(portID)
	s.reviseRouter(routerID)
	return clonePort(port), nil
}
