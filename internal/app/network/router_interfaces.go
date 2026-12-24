package network

import (
	"errors"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrRouterSubnetAttached    = errors.New("subnet is already attached to the router")
	ErrRouterSubnetOverlap     = errors.New("subnet CIDR overlaps a router interface")
	ErrRouterSubnetNoGateway   = errors.New("the subnet has no gateway IP address")
	ErrRouterSubnetNotOwned    = errors.New("subnet is not owned by the project")
	ErrRouterSubnetExternalRA  = errors.New("subnet receives RAs from an external router")
	ErrRouterInterfaceNotFound = errors.New("router interface for subnet not found")
)

func (s *Service) AddRouterInterface(projectID, routerID, subnetID string) (domain.Port, error) {
	return s.AddRouterInterfaceAs(Caller{ProjectID: projectID}, projectID, routerID, subnetID)
}

// AddRouterInterfaceAs applies Neutron's subnet ownership rule to the caller:
// an administrator may attach any subnet, another project only an RBAC-shared one.
func (s *Service) AddRouterInterfaceAs(caller Caller, projectID, routerID, subnetID string, ifMatch ...*RevisionMatch) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	subnet, err := s.routerSubnet(caller, projectID, routerID, subnetID)
	if err != nil {
		return domain.Port{}, err
	}
	if !subnet.Gateway.IsValid() {
		return domain.Port{}, refuseRouter(ErrRouterSubnetNoGateway,
			"Bad router request: Subnet for router interface must have a gateway IP.")
	}
	if !caller.Admin && subnet.ProjectID != caller.ProjectID && !s.networkTargets(subnet.NetworkID, caller.ProjectID) {
		return domain.Port{}, refuseRouter(ErrRouterSubnetNotOwned, "Bad router request: Cannot add interface to router "+
			"because subnet %s is not owned by project making the request.", subnetID)
	}

	gatewayInUse := false
	usedMACs := make(map[string]bool)
	for _, port := range s.ports {
		if port.NetworkID == subnet.NetworkID {
			usedMACs[port.MACAddress] = true
		}
		if slices.Contains(port.FixedIPs(), domain.FixedIP{SubnetID: subnetID, Address: subnet.Gateway}) {
			gatewayInUse = true
		}
	}
	if err := checkRouterSubnetAddressMode(subnet); err != nil {
		return domain.Port{}, err
	}
	if err := s.checkRouterSubnetConflicts(routerID, []domain.Subnet{subnet}); err != nil {
		return domain.Port{}, err
	}
	if !isUsableAddress(subnet, subnet.Gateway, domain.DeviceOwnerRouterInterface) {
		return domain.Port{}, &PortInvalidIPForSubnetError{Address: subnet.Gateway}
	}
	address := subnet.Gateway
	if subnet.CIDR == provisionalPDPrefix {
		if address, err = selectPortAddress(subnet, nil, s.usedSubnetAddresses(subnetID, "")); err != nil {
			return domain.Port{}, err
		}
	} else if gatewayInUse {
		return domain.Port{}, &PortIPAllocatedError{Address: subnet.Gateway, SubnetID: subnetID}
	}

	eligible, err := s.narrowToServiceSubnets(s.networks[subnet.NetworkID], domain.DeviceOwnerRouterInterface)
	if err != nil {
		return domain.Port{}, err
	}
	if !slices.Contains(eligible.SubnetIDs, subnetID) {
		return domain.Port{}, &FixedIPSubnetError{NetworkID: subnet.NetworkID, SubnetID: subnetID}
	}

	if err := checkRevision(ifMatch, s.routers[routerID].StandardAttributes); err != nil {
		return domain.Port{}, err
	}

	added := domain.FixedIP{SubnetID: subnetID, Address: address}
	if !address.Is4() && !isDelegatedSubnet(subnet) {
		if port, found := s.routerIPv6Port(routerID, subnet.NetworkID); found {
			updated := clonePort(port)
			updated.SetFixedIPs(append(updated.FixedIPs(), added))
			s.revise(&updated.StandardAttributes)
			s.ports[updated.ID] = updated
			s.scheduleRouterLocked(routerID)
			view := clonePort(updated)
			view.SetFixedIPs([]domain.FixedIP{added})
			return view, nil
		}
	}

	port, err := s.createPort(domain.Port{
		NetworkID:            subnet.NetworkID,
		ProjectID:            projectID,
		DeviceID:             routerID,
		DeviceOwner:          domain.DeviceOwnerRouterInterface,
		Binding:              domain.PortBinding{Host: domain.BindingHost},
		RouterID:             routerID,
		RouterPortType:       domain.DeviceOwnerRouterInterface,
		SubnetID:             subnetID,
		FixedIP:              address,
		PortSecurityDisabled: true,
	}, usedMACs)
	if err == nil {
		s.reviseRouter(routerID)
	}
	return port, err
}

// routerIPv6Port returns the router's interface port that takes further IPv6 prefixes of a network.
func (s *Service) routerIPv6Port(routerID, networkID string) (domain.Port, bool) {
	var found domain.Port
	for _, port := range s.ports {
		if !recordedRouterInterface(port, routerID) || port.DeviceOwner != domain.DeviceOwnerRouterInterface ||
			port.NetworkID != networkID || (found.ID != "" && found.ID < port.ID) {
			continue
		}
		if slices.ContainsFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool { return fixedIP.Address.Is6() }) {
			found = port
		}
	}
	return found, found.ID != ""
}

func checkRouterSubnetAddressMode(subnet domain.Subnet) error {
	if subnet.CIDR.Addr().Is6() && subnet.IPv6RAMode == "" && subnet.IPv6AddressMode != "" {
		return refuseRouter(ErrRouterSubnetExternalRA, "Bad router request: IPv6 subnet %s configured to receive RAs "+
			"from an external router cannot be added to Neutron Router.", subnet.ID)
	}
	return nil
}

// reviseRouter records an interface change, which Neutron also announces to
// the L3 agents.
func (s *Service) reviseRouter(routerID string) {
	router := s.routers[routerID]
	s.revise(&router.StandardAttributes)
	s.routers[routerID] = router
	s.scheduleRouterLocked(routerID)
}

func (s *Service) RemoveRouterInterface(projectID, routerID, subnetID string) (domain.Port, error) {
	return s.RemoveRouterInterfaceAs(Caller{ProjectID: projectID}, projectID, routerID, subnetID)
}

func (s *Service) RemoveRouterInterfaceAs(caller Caller, projectID, routerID, subnetID string, ifMatch ...*RevisionMatch) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.routerSubnet(caller, projectID, routerID, subnetID); err != nil {
		return domain.Port{}, err
	}
	for id, port := range s.ports {
		if !removableRouterInterface(port, routerID) || !port.UsesSubnet(subnetID) {
			continue
		}
		if err := s.checkRouterInterfaceUnused(routerID, subnetID); err != nil {
			return domain.Port{}, err
		}
		if err := checkRevision(ifMatch, s.routers[routerID].StandardAttributes); err != nil {
			return domain.Port{}, err
		}
		removed := clonePort(port)
		removed.SetFixedIPs(slices.DeleteFunc(removed.FixedIPs(), func(fixedIP domain.FixedIP) bool {
			return fixedIP.SubnetID != subnetID
		}))
		if addresses := port.FixedIPs(); len(addresses) > 1 {
			port.SetFixedIPs(slices.DeleteFunc(addresses, func(fixedIP domain.FixedIP) bool {
				return fixedIP.SubnetID == subnetID
			}))
			s.revise(&port.StandardAttributes)
			s.ports[id] = port
			s.scheduleRouterLocked(routerID)
			return removed, nil
		}
		if err := s.trunkPortDeletion(id); err != nil {
			return domain.Port{}, err
		}
		s.deletePort(id)
		s.reviseRouter(routerID)
		return removed, nil
	}
	return domain.Port{}, ErrRouterInterfaceNotFound
}

func recordedRouterInterface(port domain.Port, routerID string) bool {
	return port.RouterID == routerID && port.RouterPortType == domain.DeviceOwnerRouterInterface
}

func removableRouterInterface(port domain.Port, routerID string) bool {
	return recordedRouterInterface(port, routerID) ||
		port.DeviceID == routerID && port.DeviceOwner == domain.DeviceOwnerRouterInterface
}

func (s *Service) checkRouterInterfaceUnused(routerID, subnetID string) error {
	const refusal = "Router interface for subnet %s on router %s cannot be deleted, as it is required by one or more %s."
	if s.routerInterfaceServesFloatingIPs(routerID, subnetID) {
		return refuseRouter(ErrRouterInterfaceInUseByFloatingIP, refusal, subnetID, routerID, "floating IPs")
	}
	if s.routerRoutesUseSubnet(routerID, subnetID) {
		return refuseRouter(ErrRouterInterfaceInUseByRoute, refusal, subnetID, routerID, "routes")
	}
	return nil
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L709-L743
func (s *Service) checkRouterSubnetConflicts(routerID string, subnets []domain.Subnet) error {
	var attached []domain.Subnet
	addressed := map[string]bool{}
	for _, port := range s.ports {
		covered := s.routerPortSubnets(routerID, port)
		if len(covered) == 0 {
			continue
		}
		attached = append(attached, covered...)
		for _, fixedIP := range port.FixedIPs() {
			addressed[fixedIP.SubnetID] = true
		}
	}
	slices.SortFunc(attached, func(a, b domain.Subnet) int { return strings.Compare(a.ID, b.ID) })
	for _, subnet := range subnets {
		if addressed[subnet.ID] {
			return refuseRouter(ErrRouterSubnetAttached,
				"Bad router request: Router already has a port on subnet %s.", subnet.ID)
		}
	}
	for _, existing := range attached {
		for _, subnet := range subnets {
			if subnet.CIDR != provisionalPDPrefix && subnet.CIDR.Overlaps(existing.CIDR) {
				return refuseRouter(ErrRouterSubnetOverlap,
					"Bad router request: Cidr %s of subnet %s overlaps with cidr %s of subnet %s.",
					subnet.CIDR, subnet.ID, existing.CIDR, existing.ID)
			}
		}
	}
	return nil
}

// routerSubnet checks that the project sees both resources while the write lock is held.
func (s *Service) routerSubnet(caller Caller, projectID, routerID, subnetID string) (domain.Subnet, error) {
	if !s.ownsRouter(projectID, routerID) {
		return domain.Subnet{}, ErrRouterNotFound
	}
	subnet, ok := s.subnets[subnetID]
	if !ok || !caller.Admin && !s.subnetInScope(subnet, projectID) {
		return domain.Subnet{}, ErrSubnetNotFound
	}
	return subnet, nil
}

func (s *Service) ownsRouter(projectID, routerID string) bool {
	router, ok := s.routers[routerID]
	return ok && router.ProjectID == projectID
}
