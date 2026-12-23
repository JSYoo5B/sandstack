package network

import (
	"cmp"
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrPortInUse                     = errors.New("port is already bound to a device")
	ErrRouterPortNoFixedIP           = errors.New("router interface port requires a fixed IP address")
	ErrRouterInterfacePortNotFound   = errors.New("router interface for port not found")
	ErrRouterInterfaceSubnetMismatch = errors.New("port is not on the specified subnet")
	ErrRouterPortMultipleIPv4        = errors.New("Cannot have multiple IPv4 subnets on router port")
	ErrRouterPortOutsidePool         = errors.New("router interface port address is outside the allocation pool")
)

func (s *Service) AddRouterInterfaceByPort(projectID, routerID, portID string) (domain.Port, error) {
	return s.AddRouterInterfaceByPortAs(Caller{ProjectID: projectID}, projectID, routerID, portID)
}

// AddRouterInterfaceByPortAs accepts any port the caller can see: its own, one
// on its own network or, for an administrator, any port.
func (s *Service) AddRouterInterfaceByPortAs(caller Caller, projectID, routerID, portID string, ifMatch ...*RevisionMatch) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ownsRouter(projectID, routerID) {
		return domain.Port{}, ErrRouterNotFound
	}
	port, ok := s.ports[portID]
	if !ok || !caller.Admin && port.ProjectID != caller.ProjectID &&
		s.networks[port.NetworkID].ProjectID != caller.ProjectID {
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
		if !ok || subnet.NetworkID != port.NetworkID ||
			!subnet.CIDR.Contains(fixedIP.Address) {
			return domain.Port{}, noFixedIP
		}
		if !caller.Admin && !s.subnetInScope(subnet, caller.ProjectID) {
			return domain.Port{}, &FixedIPSubnetNotFoundError{SubnetID: subnet.ID}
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
	if err := checkRouterPortPools(caller, port, subnets); err != nil {
		return domain.Port{}, err
	}
	if err := checkRevision(ifMatch, s.routers[routerID].StandardAttributes); err != nil {
		return domain.Port{}, err
	}
	port.DeviceID = routerID
	port.DeviceOwner = domain.DeviceOwnerRouterInterface
	port.Binding.Host = domain.BindingHost
	port.RouterID = routerID
	port.RouterPortType = domain.DeviceOwnerRouterInterface
	s.revise(&port.StandardAttributes)
	s.revise(&port.StandardAttributes)
	before := s.ports[portID]
	s.ports[portID] = port
	s.scheduleDHCPLocked(port.NetworkID)
	s.replugTrunk(before)
	s.reviseRouter(routerID)
	return clonePort(port), nil
}

func (s *Service) RemoveRouterInterfaceByPort(projectID, routerID, portID, subnetID string, ifMatch ...*RevisionMatch) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ownsRouter(projectID, routerID) {
		return domain.Port{}, ErrRouterNotFound
	}
	port, ok := s.ports[portID]
	if !ok || !removableRouterInterface(port, routerID) {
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
	if err := checkRevision(ifMatch, s.routers[routerID].StandardAttributes); err != nil {
		return domain.Port{}, err
	}
	s.deletePort(portID)
	s.reviseRouter(routerID)
	return clonePort(port), nil
}

func checkRouterPortPools(caller Caller, port domain.Port, subnets []domain.Subnet) error {
	if caller.Admin {
		return nil
	}
	for _, fixedIP := range port.FixedIPs() {
		for _, subnet := range subnets {
			if subnet.ID != fixedIP.SubnetID || subnet.ProjectID == caller.ProjectID ||
				slices.ContainsFunc(subnet.AllocationPools, func(pool domain.AllocationPool) bool {
					return pool.Start.Compare(fixedIP.Address) <= 0 && fixedIP.Address.Compare(pool.End) <= 0
				}) {
				continue
			}
			return refuseRouter(ErrRouterPortOutsidePool, "Bad router request: Cannot add interface to router "+
				"because specified port %s has an IP address out of the allocation pool of subnet %s, "+
				"which is not owned by the project making the request.", port.ID, subnet.ID)
		}
	}
	return nil
}
