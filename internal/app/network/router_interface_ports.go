package network

import (
	"cmp"
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrPortInUse                     = errors.New("port is already bound to a device")
	ErrRouterPortNoFixedIP           = errors.New("router interface port requires a fixed IP address")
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
	if port.DeviceID != "" || port.RouterID != "" && port.RouterID != routerID {
		device := cmp.Or(port.DeviceID, port.RouterID)
		return domain.Port{}, refuseRouter(ErrPortInUse, "Unable to complete operation on port %s for network %s. "+
			"Port already has an attached device %s.", port.ID, port.NetworkID, device)
	}
	noFixedIP := refuseRouter(ErrRouterPortNoFixedIP,
		"Bad router request: Router port must have at least one fixed IP.")
	var subnets []domain.Subnet
	ipv4 := 0
	for _, fixedIP := range port.FixedIPs() {
		subnet, ok := s.subnets[fixedIP.SubnetID]
		if !ok || subnet.ProjectID != projectID || subnet.NetworkID != port.NetworkID ||
			!subnet.CIDR.Contains(fixedIP.Address) {
			return domain.Port{}, noFixedIP
		}
		if err := checkRouterSubnetAddressMode(subnet); err != nil {
			return domain.Port{}, err
		}
		if subnet.CIDR.Addr().Is4() {
			ipv4++
		}
		subnets = append(subnets, subnet)
	}
	if len(subnets) == 0 {
		return domain.Port{}, noFixedIP
	}
	if err := s.checkRouterSubnetConflicts(routerID, subnets); err != nil {
		return domain.Port{}, err
	}
	if ipv4 > 1 {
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
		return domain.Port{}, refuseRouter(ErrRouterInterfaceSubnetMismatch,
			"Subnet on port %s does not match the requested subnet %s.", portID, subnetID)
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
