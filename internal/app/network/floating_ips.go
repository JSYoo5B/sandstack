package network

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrFloatingIPNotFound                   = errors.New("floating IP not found")
	ErrFloatingIPNoIPv4Subnet               = errors.New("network does not contain any IPv4 subnet")
	ErrFloatingIPFixedIPWithoutPort         = errors.New("fixed_ip_address cannot be specified without a port_id")
	ErrFloatingIPPortNoIPv4                 = errors.New("cannot add a floating IP to a port without a fixed IPv4 address")
	ErrFloatingIPFixedIPNotOnPort           = errors.New("the port does not have the requested fixed IPv4 address")
	ErrExternalGatewayForFloatingIPNotFound = errors.New("external network is not reachable from the port's subnet")
	ErrFloatingIPPortAlreadyAssociated      = errors.New("the fixed IP already has a floating IP on the external network")
	ErrRouterGatewayInUseByFloatingIP       = errors.New("router gateway is required by floating IPs")
	ErrRouterInterfaceInUseByFloatingIP     = errors.New("router interface is required by floating IPs")
	ErrFloatingIPSubnetNotOnNetwork         = errors.New("the subnet does not belong to the floating network")
	ErrFloatingIPInvalidIPForSubnet         = errors.New("the floating IP address is not usable on the subnet")
	ErrFloatingIPRouterGatewayMismatch      = errors.New("router has no gateway on the floating network")
	ErrFloatingIPPortForeign                = errors.New("the port is owned by a different project")
	ErrFloatingIPPortNotServiced            = errors.New("the port cannot be assigned a floating IP")
)

type FloatingIPRequestError struct {
	Kind    error
	Message string
}

func (e *FloatingIPRequestError) Error() string { return e.Message }
func (e *FloatingIPRequestError) Unwrap() error { return e.Kind }

func refuseFloatingIP(kind error, format string, args ...any) error {
	return &FloatingIPRequestError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

func badFloatingIP(kind error, format string, args ...any) error {
	return refuseFloatingIP(kind, "Bad floatingip request: "+format+".", args...)
}

type FloatingIPPortMultipleIPv4Error struct{ PortID string }

func (e *FloatingIPPortMultipleIPv4Error) Error() string {
	return "Port " + e.PortID + " has multiple fixed IPv4 addresses.  " +
		"Must provide a specific IPv4 address when assigning a floating IP"
}

type FloatingIPDuplicateError struct {
	NetworkID string
	PortID    string
	FixedIP   netip.Addr
}

func (e *FloatingIPDuplicateError) Error() string {
	return "Failed to create a duplicate FloatingIP: for attribute(s) " +
		"['floatingnetworkid', 'fixedportid', 'fixedipaddress'] with value(s) " +
		e.NetworkID + "-" + e.PortID + "-" + e.FixedIP.String()
}

type FloatingIPCreate struct {
	NetworkID       string
	SubnetID        string
	FloatingAddress netip.Addr
	Description     string
	PortID          string
	RouterID        string
	FixedIP         netip.Addr
	QoS             *QoSAttachment
	Access          FloatingIPAccess
}

type FloatingIPAccess struct {
	Admin       bool
	AllProjects bool
}

type FloatingIPUpdate struct {
	QoS         *QoSAttachment
	Description *string
	PortID      *string
	RouterID    *string
	FixedIP     netip.Addr
	Access      FloatingIPAccess
}

func (s *Service) CreateFloatingIP(projectID string, request FloatingIPCreate) (domain.FloatingIP, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createFloatingIPLocked(projectID, request)
}

func (s *Service) createFloatingIPLocked(projectID string, request FloatingIPCreate) (domain.FloatingIP, error) {
	if err := s.checkFloatingIPQuotaLocked(projectID); err != nil {
		return domain.FloatingIP{}, err
	}

	network, ok := s.networks[request.NetworkID]
	if !ok || !request.Access.AllProjects && !s.visibleNetwork(network, projectID) {
		return domain.FloatingIP{}, &NetworkNotFoundError{ID: request.NetworkID}
	}
	if !network.External {
		return domain.FloatingIP{}, badFloatingIP(ErrNetworkNotExternal,
			"Network %s is not a valid external network", network.ID)
	}
	if len(s.ipv4SubnetIDs(network)) == 0 {
		return domain.FloatingIP{}, badFloatingIP(ErrFloatingIPNoIPv4Subnet,
			"Network %s does not contain any IPv4 subnet", network.ID)
	}
	if err := s.checkQoSTarget(request.QoS); err != nil {
		return domain.FloatingIP{}, err
	}
	var requests []FixedIPRequest
	if request.SubnetID != "" || request.FloatingAddress.IsValid() {
		requests = []FixedIPRequest{{SubnetID: request.SubnetID, Address: request.FloatingAddress}}
	}
	network, _, err := s.candidateSubnetsLocked(
		network, domain.DeviceOwnerFloatingIP, "", requests, len(requests) > 0)
	if err != nil {
		return domain.FloatingIP{}, err
	}
	subnet, err := s.floatingIPSubnet(network, request)
	if err != nil {
		return domain.FloatingIP{}, err
	}
	usedMACs := make(map[string]bool)
	usedIPs := make(map[netip.Addr]bool)
	for _, port := range s.ports {
		if port.NetworkID == network.ID {
			usedMACs[port.MACAddress] = true
		}
	}
	for address := range s.usedSubnetAddresses(subnet.ID, "") {
		usedIPs[address] = true
	}
	var requested *netip.Addr
	if request.FloatingAddress.IsValid() {
		requested = &request.FloatingAddress
	}
	address, err := selectPortAddress(subnet, requested, usedIPs)
	if err != nil {
		return domain.FloatingIP{}, err
	}

	floatingIP := domain.FloatingIP{
		ProjectID:          projectID,
		Description:        request.Description,
		FloatingNetworkID:  network.ID,
		FloatingAddress:    address,
		Status:             domain.FloatingIPStatusDown,
		StandardAttributes: s.newStandardAttributes(0),
		QoSPolicyID:        request.QoS.apply(""),
	}
	id, err := s.allocateID(nil)
	if err != nil {
		return domain.FloatingIP{}, err
	}
	floatingIP.ID = id
	portID := request.PortID
	if err := s.associateFloatingIP(&floatingIP, &portID, request.FixedIP, request.RouterID, request.Access); err != nil {
		return domain.FloatingIP{}, err
	}
	s.floatingIPs[id] = floatingIP
	port, err := s.createPort(domain.Port{
		NetworkID:            network.ID,
		DeviceID:             id,
		DeviceOwner:          domain.DeviceOwnerFloatingIP,
		SubnetID:             subnet.ID,
		FixedIP:              address,
		PortSecurityDisabled: true,
	}, usedMACs)
	if err != nil {
		delete(s.floatingIPs, id)
		return domain.FloatingIP{}, err
	}
	floatingIP.FloatingPortID = port.ID
	s.storeFloatingIP(floatingIP)
	return cloneFloatingIP(floatingIP), nil
}

// ExternalAddressExhaustedError reports a floating IP port without an IPv4 address.
type ExternalAddressExhaustedError struct{ NetworkID string }

func (e *ExternalAddressExhaustedError) Error() string {
	return "Unable to find any IP address on external network " + e.NetworkID + "."
}

func (s *Service) ipv4SubnetIDs(network domain.Network) []string {
	return slices.DeleteFunc(slices.Clone(network.SubnetIDs), func(id string) bool {
		return !s.subnets[id].CIDR.Addr().Is4()
	})
}

func cloneFloatingIP(floatingIP domain.FloatingIP) domain.FloatingIP {
	floatingIP.Tags = slices.Clone(floatingIP.Tags)
	return floatingIP
}

func (s *Service) floatingIPSubnet(network domain.Network, request FloatingIPCreate) (domain.Subnet, error) {
	if request.SubnetID == "" {
		if !request.FloatingAddress.IsValid() {
			ipv4Subnets := s.ipv4SubnetIDs(network)
			if len(ipv4Subnets) == 0 {
				return domain.Subnet{}, &ExternalAddressExhaustedError{NetworkID: network.ID}
			}
			for _, id := range ipv4Subnets {
				if _, err := selectPortAddress(s.subnets[id], nil, s.usedSubnetAddresses(id, "")); err == nil {
					return s.subnets[id], nil
				}
			}
			return s.subnets[ipv4Subnets[0]], nil
		}
		for _, id := range network.SubnetIDs {
			if isUsableIPv4(s.subnets[id], request.FloatingAddress) {
				return s.subnets[id], nil
			}
		}
		return domain.Subnet{}, &PortInvalidIPForNetworkError{Address: request.FloatingAddress}
	}
	subnet, ok := s.subnets[request.SubnetID]
	if !ok {
		return domain.Subnet{}, ErrSubnetNotFound
	}
	if subnet.NetworkID != network.ID {
		return domain.Subnet{}, ErrFloatingIPSubnetNotOnNetwork
	}
	if !slices.Contains(network.SubnetIDs, subnet.ID) {
		return domain.Subnet{}, &FixedIPSubnetError{NetworkID: network.ID, SubnetID: subnet.ID}
	}
	if !subnet.CIDR.Addr().Is4() {
		return domain.Subnet{}, &ExternalAddressExhaustedError{NetworkID: network.ID}
	}
	if request.FloatingAddress.IsValid() && !isUsableIPv4(subnet, request.FloatingAddress) {
		return domain.Subnet{}, &FloatingIPInvalidIPForSubnetError{Address: request.FloatingAddress}
	}
	return subnet, nil
}

func (s *Service) GetFloatingIP(projectID, floatingIPID string) (domain.FloatingIP, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	floatingIP, ok := s.floatingIPs[floatingIPID]
	if !ok || floatingIP.ProjectID != projectID {
		return domain.FloatingIP{}, ErrFloatingIPNotFound
	}
	return cloneFloatingIP(floatingIP), nil
}

func (s *Service) UpdateFloatingIP(
	projectID, floatingIPID string,
	changes FloatingIPUpdate,
	ifMatch ...*RevisionMatch,
) (domain.FloatingIP, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	floatingIP, ok := s.floatingIPs[floatingIPID]
	if !ok || floatingIP.ProjectID != projectID {
		return domain.FloatingIP{}, ErrFloatingIPNotFound
	}
	if err := s.checkQoSTarget(changes.QoS); err != nil {
		return domain.FloatingIP{}, err
	}
	original := cloneFloatingIP(floatingIP)
	floatingIP.QoSPolicyID = changes.QoS.apply(floatingIP.QoSPolicyID)
	requestedRouterID := ""
	if changes.RouterID != nil {
		requestedRouterID = *changes.RouterID
	}
	if err := s.associateFloatingIP(&floatingIP, changes.PortID, changes.FixedIP, requestedRouterID, changes.Access); err != nil {
		return domain.FloatingIP{}, err
	}
	if s.floatingIPForwarded(floatingIPID) {
		if floatingIP.PortID != "" {
			return domain.FloatingIP{}, ErrFloatingIPInUseByForwarding
		}
		floatingIP.RouterID = original.RouterID
	}
	if changes.Description != nil {
		floatingIP.Description = *changes.Description
	}
	if err := checkRevision(ifMatch, original.StandardAttributes); err != nil {
		return domain.FloatingIP{}, err
	}
	s.reviseIfChanged(original, floatingIP, &floatingIP.StandardAttributes)
	s.storeFloatingIP(floatingIP)
	return cloneFloatingIP(floatingIP), nil
}

func (s *Service) DeleteFloatingIP(projectID, floatingIPID string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	floatingIP, ok := s.floatingIPs[floatingIPID]
	if !ok || floatingIP.ProjectID != projectID {
		return ErrFloatingIPNotFound
	}
	if s.floatingIPForwarded(floatingIPID) {
		return ErrFloatingIPInUseByForwarding
	}
	if err := checkRevision(ifMatch, floatingIP.StandardAttributes); err != nil {
		return err
	}
	return s.removeFloatingIPLocked(floatingIP)
}

func (s *Service) removeFloatingIPLocked(floatingIP domain.FloatingIP) error {
	if err := s.trunkPortDeletion(floatingIP.FloatingPortID); err != nil {
		return err
	}
	s.deletePort(floatingIP.FloatingPortID)
	delete(s.floatingIPs, floatingIP.ID)
	delete(s.fipDetailUnavailable, floatingIP.ID)
	return nil
}

// NetworkFloatingIPNotFoundError reports the floating IP of another project
// that stops a network owner from deleting the network.
type NetworkFloatingIPNotFoundError struct{ FloatingIPID string }

func (e *NetworkFloatingIPNotFoundError) Error() string {
	return ErrFloatingIPNotFound.Error() + ": " + e.FloatingIPID
}

func (e *NetworkFloatingIPNotFoundError) Unwrap() error { return ErrFloatingIPNotFound }

// deleteIdleFloatingIPsLocked deletes the network's floating IPs that have
// neither a port nor a router.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L1802-L1808
func (s *Service) deleteIdleFloatingIPsLocked(caller Caller, projectID, networkID string) error {
	for _, id := range slices.Sorted(maps.Keys(s.floatingIPs)) {
		floatingIP := s.floatingIPs[id]
		if floatingIP.FloatingNetworkID != networkID || floatingIP.PortID != "" || floatingIP.RouterID != "" {
			continue
		}
		if !caller.Admin && floatingIP.ProjectID != projectID {
			return &NetworkFloatingIPNotFoundError{FloatingIPID: id}
		}
		if err := s.removeFloatingIPLocked(floatingIP); err != nil {
			return err
		}
	}
	return nil
}

type FloatingIPListFilter struct {
	IDs               []string
	Descriptions      []string
	Revisions         RevisionFilter
	ProjectIDs        []string
	TenantIDs         []string
	NetworkIDs        []string
	PortIDs           []string
	RouterIDs         []string
	Statuses          []string
	FixedAddresses    []string
	FloatingAddresses []string
	Tags              TagFilter
	AllProjects       bool
}

func (f FloatingIPListFilter) matches(floatingIP domain.FloatingIP) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, floatingIP.ID)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, floatingIP.Description)) &&
		f.Revisions.matches(floatingIP.StandardAttributes) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, floatingIP.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, floatingIP.ProjectID)) &&
		(len(f.NetworkIDs) == 0 || slices.Contains(f.NetworkIDs, floatingIP.FloatingNetworkID)) &&
		(len(f.PortIDs) == 0 || (floatingIP.PortID != "" && slices.Contains(f.PortIDs, floatingIP.PortID))) &&
		(len(f.RouterIDs) == 0 || (floatingIP.RouterID != "" && slices.Contains(f.RouterIDs, floatingIP.RouterID))) &&
		(len(f.Statuses) == 0 || slices.Contains(f.Statuses, floatingIP.Status)) &&
		(len(f.FixedAddresses) == 0 ||
			(floatingIP.FixedIP.IsValid() && slices.Contains(f.FixedAddresses, floatingIP.FixedIP.String()))) &&
		(len(f.FloatingAddresses) == 0 || slices.Contains(f.FloatingAddresses, floatingIP.FloatingAddress.String())) &&
		f.Tags.matches(floatingIP.Tags)
}

func (s *Service) ListFloatingIPs(projectID string, filter FloatingIPListFilter) []domain.FloatingIP {
	page, _ := s.ListFloatingIPsPage(projectID, filter, FloatingIPPageOptions{})
	return page.Items
}

func (s *Service) ListFloatingIPsPage(
	projectID string,
	filter FloatingIPListFilter,
	options FloatingIPPageOptions,
) (Page[domain.FloatingIP], error) {
	floatingIPs := []domain.FloatingIP{}
	var marker *domain.FloatingIP
	s.mu.RLock()
	if options.Limit > 0 && options.Marker != "" {
		if floatingIP, exists := s.floatingIPs[options.Marker]; exists &&
			(filter.AllProjects || floatingIP.ProjectID == projectID) {
			marker = &floatingIP
		}
	}
	for _, floatingIP := range s.floatingIPs {
		if (filter.AllProjects || floatingIP.ProjectID == projectID) && filter.matches(floatingIP) {
			floatingIPs = append(floatingIPs, cloneFloatingIP(floatingIP))
		}
	}
	s.mu.RUnlock()
	return paginate(floatingIPs, options.PageOptions, marker, floatingIPSortFields,
		func(floatingIP domain.FloatingIP) string { return floatingIP.ID },
	), nil
}

func (s *Service) associateFloatingIP(
	floatingIP *domain.FloatingIP,
	portID *string,
	fixedIP netip.Addr,
	requestedRouterID string,
	access FloatingIPAccess,
) error {
	if fixedIP.IsValid() && (portID == nil || *portID == "") {
		return badFloatingIP(ErrFloatingIPFixedIPWithoutPort, "fixed_ip_address cannot be specified without a port_id")
	}
	target := floatingIP.PortID
	if portID != nil {
		target = *portID
	}
	if target == "" {
		if requestedRouterID != "" {
			if err := s.validateFloatingIPRouter(*floatingIP, requestedRouterID, access); err != nil {
				return err
			}
			floatingIP.RouterID = requestedRouterID
		} else if floatingIP.PortID != "" {
			floatingIP.RouterID = ""
		}
		floatingIP.PortID, floatingIP.FixedIP = "", netip.Addr{}
		return nil
	}

	port, ok := s.ports[target]
	if !ok || !access.Admin && port.ProjectID != floatingIP.ProjectID {
		if ok && s.networks[port.NetworkID].ProjectID == floatingIP.ProjectID {
			return badFloatingIP(ErrFloatingIPPortForeign, "Cannot process floating IP association with "+
				"Port %s, since that port is owned by a different project", port.ID)
		}
		return ErrPortNotFound
	}
	if port.DeviceOwner == deviceOwnerDHCP {
		// Neutron leaves the placeholder in this message.
		// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L1377-L1380
		return badFloatingIP(ErrFloatingIPPortNotServiced, "%s", "Port %(id)s is unable to be assigned a floating IP")
	}
	internal, err := floatingIPInternalAddress(port, fixedIP)
	if err != nil {
		return err
	}
	routerID := requestedRouterID
	if routerID != "" {
		if err := s.validateFloatingIPRouter(*floatingIP, routerID, access); err != nil {
			return err
		}
	} else {
		routerID, err = s.floatingIPRouter(port.NetworkID, internal, floatingIP.FloatingNetworkID)
		if errors.Is(err, ErrExternalGatewayForFloatingIPNotFound) {
			return refuseFloatingIP(ErrExternalGatewayForFloatingIPNotFound,
				"External network %s is not reachable from subnet %s.  "+
					"Therefore, cannot associate Port %s with a Floating IP.",
				floatingIP.FloatingNetworkID, internal.SubnetID, port.ID)
		}
		if err != nil {
			return err
		}
	}
	if err := s.checkFloatingIPSocket(*floatingIP, target, internal.Address); err != nil {
		return err
	}
	// Neutron retains a router-only allocation's hosting router after validating
	// the router selected for its newly associated port.
	if floatingIP.PortID == "" && floatingIP.RouterID != "" {
		routerID = floatingIP.RouterID
	}
	floatingIP.PortID, floatingIP.FixedIP, floatingIP.RouterID = target, internal.Address, routerID
	return nil
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1443-L1481
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/models/l3.py#L109-L113
func (s *Service) checkFloatingIPSocket(floatingIP domain.FloatingIP, portID string, address netip.Addr) error {
	for _, other := range s.floatingIPs {
		if other.ID == floatingIP.ID || other.PortID != portID ||
			other.FloatingNetworkID != floatingIP.FloatingNetworkID || other.FixedIP != address {
			continue
		}
		if portID == floatingIP.PortID {
			return &FloatingIPDuplicateError{
				NetworkID: floatingIP.FloatingNetworkID, PortID: portID, FixedIP: address,
			}
		}
		return refuseFloatingIP(ErrFloatingIPPortAlreadyAssociated,
			"Cannot associate floating IP %s (%s) with port %s using fixed IP %s, "+
				"as that fixed IP already has a floating IP on external network %s.",
			floatingIP.FloatingAddress, floatingIP.ID, portID, address, floatingIP.FloatingNetworkID)
	}
	return nil
}

func (s *Service) validateFloatingIPRouter(
	floatingIP domain.FloatingIP, routerID string, access FloatingIPAccess,
) error {
	router, ok := s.routers[routerID]
	if !ok || !access.AllProjects && router.ProjectID != floatingIP.ProjectID {
		return ErrRouterNotFound
	}
	if _, found := gatewayOnNetwork(router, floatingIP.FloatingNetworkID); !found {
		return ErrFloatingIPRouterGatewayMismatch
	}
	return nil
}

func floatingIPInternalAddress(port domain.Port, requested netip.Addr) (domain.FixedIP, error) {
	if requested.IsValid() {
		index := slices.IndexFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool {
			return fixedIP.Address == requested
		})
		if !requested.Is4() {
			return domain.FixedIP{}, badFloatingIP(ErrFloatingIPFixedIPNotOnPort,
				"Cannot process floating IP association with %s, since that is not an IPv4 address", requested)
		}
		if index < 0 {
			return domain.FixedIP{}, badFloatingIP(ErrFloatingIPFixedIPNotOnPort,
				"Port %s does not have fixed ip %s", port.ID, requested)
		}
		return port.FixedIPs()[index], nil
	}
	var ipv4 []domain.FixedIP
	for _, fixedIP := range port.FixedIPs() {
		if fixedIP.Address.Is4() {
			ipv4 = append(ipv4, fixedIP)
		}
	}
	switch len(ipv4) {
	case 0:
		return domain.FixedIP{}, badFloatingIP(ErrFloatingIPPortNoIPv4,
			"Cannot add floating IP to port %s that has no fixed IPv4 addresses", port.ID)
	case 1:
		return ipv4[0], nil
	default:
		return domain.FixedIP{}, &FloatingIPPortMultipleIPv4Error{PortID: port.ID}
	}
}

func gatewayOnNetwork(router domain.Router, networkID string) (domain.RouterGateway, bool) {
	if router.Gateway != nil && router.Gateway.NetworkID == networkID {
		return *router.Gateway, true
	}
	index := slices.IndexFunc(router.ExtraGateways, func(gateway domain.RouterGateway) bool {
		return gateway.NetworkID == networkID
	})
	if index < 0 {
		return domain.RouterGateway{}, false
	}
	return router.ExtraGateways[index], true
}

func (s *Service) floatingIPRouter(networkID string, internal domain.FixedIP, externalNetworkID string) (string, error) {
	subnet := s.subnets[internal.SubnetID]
	var candidates []string
	for _, routerPort := range s.ports {
		if routerPort.RouterPortType != domain.DeviceOwnerRouterInterface ||
			routerPort.NetworkID != networkID || !routerPort.UsesSubnet(internal.SubnetID) {
			continue
		}
		router, ok := s.routers[routerPort.RouterID]
		external, found := gatewayOnNetwork(router, externalNetworkID)
		if !ok || !found {
			continue
		}
		if gateway := s.ports[external.PortID]; gateway.DeviceID != router.ID ||
			gateway.DeviceOwner != domain.DeviceOwnerRouterGateway {
			continue
		}
		if subnet.Gateway.IsValid() && slices.ContainsFunc(routerPort.FixedIPs(), func(fixedIP domain.FixedIP) bool {
			return fixedIP.SubnetID == internal.SubnetID && fixedIP.Address == subnet.Gateway
		}) {
			return router.ID, nil
		}
		candidates = append(candidates, router.ID)
	}
	if len(candidates) == 0 {
		return "", ErrExternalGatewayForFloatingIPNotFound
	}
	return slices.Min(candidates), nil
}

func (s *Service) storeFloatingIP(floatingIP domain.FloatingIP) {
	previous := floatingIP.Status
	floatingIP.Status = domain.FloatingIPStatusDown
	if floatingIP.PortID != "" || s.floatingIPForwarded(floatingIP.ID) {
		floatingIP.Status = domain.FloatingIPStatusActive
	}
	if floatingIP.Status != previous {
		s.revise(&floatingIP.StandardAttributes)
	}
	s.floatingIPs[floatingIP.ID] = floatingIP
}

var ErrPortFloatingIPAssociated = errors.New("port has an associated floating IP")

func (s *Service) checkPortFloatingIPsVisible(projectID, portID string) error {
	if projectID == "" {
		return nil
	}
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.PortID == portID && floatingIP.ProjectID != projectID {
			return ErrPortFloatingIPAssociated
		}
	}
	return nil
}

func (s *Service) disassociatePortFloatingIPs(portID string) {
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.PortID == portID {
			floatingIP.PortID, floatingIP.FixedIP, floatingIP.RouterID = "", netip.Addr{}, ""
			floatingIP.Status = domain.FloatingIPStatusDown
			s.revise(&floatingIP.StandardAttributes)
			s.floatingIPs[floatingIP.ID] = floatingIP
		}
	}
}

func (s *Service) routerGatewayServesFloatingIPs(routerID string) bool {
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.RouterID == routerID {
			return true
		}
	}
	return false
}

func (s *Service) routerInterfaceServesFloatingIPs(routerID, subnetID string) bool {
	for _, forwarding := range s.portForwardings {
		if s.floatingIPs[forwarding.FloatingIPID].RouterID != routerID {
			continue
		}
		for _, fixedIP := range s.ports[forwarding.InternalPortID].FixedIPs() {
			if fixedIP.Address == forwarding.InternalIP && fixedIP.SubnetID == subnetID {
				return true
			}
		}
	}
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.RouterID != routerID {
			continue
		}
		for _, fixedIP := range s.ports[floatingIP.PortID].FixedIPs() {
			if fixedIP.Address == floatingIP.FixedIP && fixedIP.SubnetID == subnetID {
				return true
			}
		}
	}
	return false
}

func (s *Service) portFloatingIPAddresses(portID string) []netip.Addr {
	var addresses []netip.Addr
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.PortID == portID {
			addresses = append(addresses, floatingIP.FixedIP)
		}
	}
	return addresses
}

// FloatingIPPort returns the associated port, whichever project owns it.
func (s *Service) FloatingIPPort(floatingIP domain.FloatingIP) (domain.Port, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	port, found := s.ports[floatingIP.PortID]
	return clonePort(port), found
}
