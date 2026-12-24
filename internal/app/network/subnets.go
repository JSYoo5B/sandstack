package network

import (
	"errors"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrSubnetNotFound         = errors.New("subnet not found")
	ErrSubnetDHCPIncompatible = errors.New("subnet has a prefix length that is incompatible with DHCP service enabled")
	ErrSubnetCIDR             = errors.New("Invalid input for operation: 0 is not allowed as CIDR prefix length.")
	ErrSubnetOverlap          = errors.New("subnet CIDR overlaps another subnet on the network")
	ErrSubnetInUse            = errors.New("subnet has allocated port addresses")
)

type SubnetOverlapError struct {
	CIDR      netip.Prefix
	NetworkID string
}

func (e *SubnetOverlapError) Error() string {
	return ErrSubnetOverlap.Error() + ": " + e.CIDR.String()
}

func (e *SubnetOverlapError) Unwrap() error { return ErrSubnetOverlap }

var (
	ErrSubnetForbidden = errors.New("subnet is owned by another project")
)

type SubnetCreate struct {
	Name        string
	Description string
	CIDR        netip.Prefix
	EnableDHCP  bool
	// A nil Gateway selects the default. A pointer to an invalid address omits the gateway.
	Gateway         *netip.Addr
	DNSNameservers  []netip.Addr
	HostRoutes      []domain.SubnetHostRoute
	AllocationPools []domain.AllocationPool

	IPVersion            int
	IPv6AddressMode      string
	IPv6RAMode           string
	SubnetPoolID         string
	UseDefaultSubnetPool bool
	PrefixLen            *int
	Caller               Caller

	ServiceTypes      []string
	DNSPublishFixedIP bool
	SegmentID         string
}

func (s *Service) CreateSubnet(projectID, networkID string, options SubnetCreate) (domain.Subnet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createSubnetLocked(projectID, networkID, options)
}

func (s *Service) createSubnetLocked(projectID, networkID string, options SubnetCreate) (domain.Subnet, error) {
	if err := s.checkSubnetQuotaLocked(projectID); err != nil {
		return domain.Subnet{}, err
	}

	if options.CIDR.IsValid() && options.PrefixLen != nil {
		return domain.Subnet{}, &SubnetRequestError{Message: errSubnetPoolCIDRAndPrefixLen}
	}
	poolID, err := s.requestedSubnetPoolLocked(options)
	if err != nil {
		return domain.Subnet{}, err
	}
	if poolID == "" && !options.CIDR.IsValid() {
		return domain.Subnet{}, &SubnetRequestError{Message: errSubnetPoolNoCIDR}
	}
	if poolID != "" && !options.CIDR.IsValid() && len(options.AllocationPools) > 0 {
		return domain.Subnet{}, &SubnetRequestError{Message: errSubnetPoolAllocationPools}
	}
	prefix := options.CIDR
	version := options.IPVersion
	if prefix.IsValid() {
		prefix = prefix.Masked()
		if version == 0 {
			version = prefixIPVersion(prefix)
		}
	}
	delegated := poolID == domain.PrefixDelegationPoolID
	if delegated && !prefix.IsValid() {
		if err := validatePrefixDelegation(version, options); err != nil {
			return domain.Subnet{}, err
		}
		prefix = provisionalPDPrefix
		if !options.EnableDHCP {
			options.IPv6RAMode, options.IPv6AddressMode = "", ""
		}
	} else {
		if err := validateSubnetCreate(version, prefix, delegated, options); err != nil {
			return domain.Subnet{}, err
		}
		if delegated {
			poolID, delegated = "", false
		}
	}

	network, ok := s.networks[networkID]
	if !ok || !options.Caller.Admin && network.ProjectID != projectID {
		return domain.Subnet{}, ErrNetworkNotFound
	}
	if err := checkSubnetMTU(network, network.MTU(), version); err != nil {
		return domain.Subnet{}, err
	}
	if poolID != "" && !delegated {
		options.CIDR = prefix
		prefix, err = s.allocateFromSubnetPoolLocked(poolID, options)
		if err != nil {
			return domain.Subnet{}, err
		}
		if !options.CIDR.IsValid() && options.Gateway == nil {
			// The subnet pool allocator gives both IP versions the first address after the network address.
			// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/subnet_alloc.py#L132-L155
			if first := prefix.Addr().Next(); first.IsValid() && first.Is6() {
				options.Gateway = &first
			}
		}
	}
	gateway, err := subnetGateway(prefix, options.Gateway)
	if err != nil {
		return domain.Subnet{}, err
	}
	pools, err := subnetAllocationPools(prefix, gateway, options.AllocationPools)
	if err != nil {
		return domain.Subnet{}, err
	}
	if prefix.Bits() < 1 {
		return domain.Subnet{}, ErrSubnetCIDR
	}
	for _, subnetID := range network.SubnetIDs {
		if cidr := s.subnets[subnetID].CIDR; cidr != provisionalPDPrefix && cidr.Overlaps(prefix) {
			return domain.Subnet{}, &SubnetOverlapError{CIDR: prefix, NetworkID: networkID}
		}
	}
	if err := s.checkNetworkSubnetPoolsLocked(network, prefixIPVersion(prefix), poolID); err != nil {
		return domain.Subnet{}, err
	}
	if err := s.checkNewSubnetSegmentLocked(network, options.SegmentID, options.ServiceTypes); err != nil {
		return domain.Subnet{}, err
	}
	id, err := s.allocateID(nil)
	if err != nil {
		return domain.Subnet{}, err
	}
	subnet := domain.Subnet{
		ID:                 id,
		NetworkID:          networkID,
		ProjectID:          projectID,
		External:           network.External,
		Name:               options.Name,
		Description:        options.Description,
		CIDR:               prefix,
		SubnetPoolID:       poolID,
		EnableDHCP:         options.EnableDHCP,
		DNSNameservers:     slices.Clone(options.DNSNameservers),
		HostRoutes:         slices.Clone(options.HostRoutes),
		Gateway:            gateway,
		AllocationPools:    pools,
		IPv6AddressMode:    options.IPv6AddressMode,
		IPv6RAMode:         options.IPv6RAMode,
		StandardAttributes: s.newStandardAttributes(0),
		ServiceTypes:       slices.Clone(options.ServiceTypes),
		DNSPublishFixedIP:  options.DNSPublishFixedIP,
		SegmentID:          options.SegmentID,
	}
	if subnet.SegmentID != "" && subnet.Gateway.IsValid() {
		subnet.HostRoutes = s.peerHostRoutesLocked(subnet, subnet.HostRoutes, netip.Addr{})
		if len(subnet.HostRoutes) > maxPeerHostRoutes {
			return domain.Subnet{}, &HostRoutesExhaustedError{SubnetID: "new subnet"}
		}
	}
	s.subnets[id] = subnet
	network.SubnetIDs = append(network.SubnetIDs, id)
	slices.Sort(network.SubnetIDs)
	s.revise(&network.StandardAttributes)
	s.networks[networkID] = network
	if subnet.SegmentID != "" && len(network.SubnetIDs) > 1 {
		s.refreshPeerHostRoutesLocked(networkID, netip.Prefix{})
		subnet = s.subnets[id]
	}
	s.scheduleDHCPLocked(networkID)
	if isAutoAddressSubnet(subnet) {
		s.addSubnetAutoAddressesLocked(subnet)
	} else if network.External {
		s.addSubnetToRouterGatewaysLocked(subnet)
	}
	return copySubnet(subnet), nil
}

func lastAddress(prefix netip.Prefix) netip.Addr {
	address := prefix.Masked().Addr().AsSlice()
	for bit := prefix.Bits(); bit < len(address)*8; bit++ {
		address[bit/8] |= 0x80 >> (bit % 8)
	}
	last, _ := netip.AddrFromSlice(address)
	return last
}

func (s *Service) GetSubnet(projectID, subnetID string) (domain.Subnet, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	subnet, ok := s.subnets[subnetID]
	if !ok || !s.visibleSubnet(subnet, projectID) {
		return domain.Subnet{}, ErrSubnetNotFound
	}
	return copySubnet(subnet), nil
}

func (s *Service) visibleSubnet(subnet domain.Subnet, projectID string) bool {
	network := s.networks[subnet.NetworkID]
	return subnet.ProjectID == projectID || s.networkExternalTo(network, projectID) ||
		s.networkSharedWith(network.ID, projectID)
}

func (s *Service) ownedSubnet(projectID, subnetID string) (domain.Subnet, error) {
	subnet, ok := s.subnets[subnetID]
	if !ok || !s.visibleSubnet(subnet, projectID) {
		return domain.Subnet{}, ErrSubnetNotFound
	}
	if subnet.ProjectID != projectID && s.networks[subnet.NetworkID].ProjectID != projectID {
		return domain.Subnet{}, ErrSubnetForbidden
	}
	return subnet, nil
}

type SubnetUpdate struct {
	Name            *string
	Description     *string
	EnableDHCP      *bool
	Gateway         *netip.Addr
	AllocationPools []domain.AllocationPool
	DNSNameservers  []netip.Addr
	HostRoutes      []domain.SubnetHostRoute

	// A nil ServiceTypes keeps the stored list.
	ServiceTypes      []string
	DNSPublishFixedIP *bool
	// A nil SegmentID keeps the association; an empty one removes it.
	SegmentID *string
}

func (s *Service) UpdateSubnet(projectID, subnetID string, changes SubnetUpdate, ifMatch ...*RevisionMatch) (domain.Subnet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	subnet, err := s.ownedSubnet(projectID, subnetID)
	if err != nil {
		return domain.Subnet{}, err
	}
	if err := validateSubnetUpdatePrefix(subnet, changes); err != nil {
		return domain.Subnet{}, err
	}
	original := subnet
	originalGateway := subnet.Gateway
	if changes.Gateway != nil {
		gateway, err := s.validateSubnetGatewayChange(subnet, changes.Gateway)
		if err != nil {
			return domain.Subnet{}, err
		}
		subnet.Gateway = gateway
	}
	if err := validateSubnetUpdateAttributes(original, changes); err != nil {
		return domain.Subnet{}, err
	}
	if changes.AllocationPools != nil {
		pools, err := validateAllocationPools(subnet.CIDR, changes.AllocationPools)
		if err != nil {
			return domain.Subnet{}, err
		}
		subnet.AllocationPools = pools
	}
	if subnet.Gateway != originalGateway || changes.AllocationPools != nil {
		pools := subnet.AllocationPools
		if changes.AllocationPools != nil {
			pools = changes.AllocationPools
		}
		if err := validateGatewayOutsidePools(subnet.Gateway, pools); err != nil {
			return domain.Subnet{}, err
		}
	}
	if changes.SegmentID != nil {
		if err := s.checkSubnetSegmentUpdateLocked(subnet, *changes.SegmentID); err != nil {
			return domain.Subnet{}, err
		}
		subnet.SegmentID = *changes.SegmentID
	}
	if changes.Name != nil {
		subnet.Name = *changes.Name
	}
	if changes.Description != nil {
		subnet.Description = *changes.Description
	}
	if changes.EnableDHCP != nil {
		subnet.EnableDHCP = *changes.EnableDHCP
	}
	if changes.DNSNameservers != nil {
		subnet.DNSNameservers = slices.Clone(changes.DNSNameservers)
	}
	if changes.HostRoutes != nil {
		subnet.HostRoutes = slices.Clone(changes.HostRoutes)
	}
	if changes.ServiceTypes != nil {
		subnet.ServiceTypes = slices.Clone(changes.ServiceTypes)
	}
	if changes.DNSPublishFixedIP != nil {
		subnet.DNSPublishFixedIP = *changes.DNSPublishFixedIP
	}
	if subnet.SegmentID != "" &&
		(!slices.Equal(subnet.HostRoutes, original.HostRoutes) || subnet.Gateway != originalGateway) {
		var oldGateway netip.Addr
		if subnet.Gateway != originalGateway {
			oldGateway = originalGateway
		}
		routes := s.peerHostRoutesLocked(subnet, subnet.HostRoutes, oldGateway)
		if !sameRoutes(subnet.HostRoutes, routes) {
			if len(routes) > maxPeerHostRoutes {
				return domain.Subnet{}, &HostRoutesExhaustedError{SubnetID: subnet.ID}
			}
			subnet.HostRoutes = routes
		}
	}
	if err := checkRevision(ifMatch, original.StandardAttributes); err != nil {
		return domain.Subnet{}, err
	}
	if subnetCoreAttributes(original) != subnetCoreAttributes(subnet) ||
		!slices.Equal(original.ServiceTypes, subnet.ServiceTypes) {
		s.revise(&subnet.StandardAttributes)
		network := s.networks[subnet.NetworkID]
		s.revise(&network.StandardAttributes)
		s.networks[network.ID] = network
	}
	s.subnets[subnetID] = subnet
	return copySubnet(subnet), nil
}

type SubnetListFilter struct {
	IDs          []string
	Names        []string
	Descriptions []string
	Revisions    RevisionFilter
	IPVersions   []string
	ProjectIDs   []string
	TenantIDs    []string
	NetworkIDs   []string
	PoolIDs      []string
	SegmentIDs   []string
	CIDRs        []netip.Prefix
	GatewayIPs   []string
	DHCPStates   []bool
	Tags         TagFilter
	Shared       []bool
	External     []bool
	AllProjects  bool

	IPv6AddressModes []string
	IPv6RAModes      []string
}

func (f SubnetListFilter) matches(subnet domain.Subnet) bool {
	ipVersion := "6"
	if subnet.CIDR.Addr().Is4() {
		ipVersion = "4"
	}
	gatewayMatches := len(f.GatewayIPs) == 0 ||
		(subnet.Gateway.IsValid() && slices.Contains(f.GatewayIPs, subnet.Gateway.String()))
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, subnet.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, subnet.Name)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, subnet.Description)) &&
		f.Revisions.matches(subnet.StandardAttributes) &&
		(len(f.PoolIDs) == 0 || subnet.SubnetPoolID != "" && slices.Contains(f.PoolIDs, subnet.SubnetPoolID)) &&
		(len(f.SegmentIDs) == 0 || subnet.SegmentID != "" && slices.Contains(f.SegmentIDs, subnet.SegmentID)) &&
		(len(f.IPv6AddressModes) == 0 || subnet.IPv6AddressMode != "" && slices.Contains(f.IPv6AddressModes, subnet.IPv6AddressMode)) &&
		(len(f.IPv6RAModes) == 0 || subnet.IPv6RAMode != "" && slices.Contains(f.IPv6RAModes, subnet.IPv6RAMode)) &&
		(len(f.IPVersions) == 0 || slices.Contains(f.IPVersions, ipVersion)) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, subnet.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, subnet.ProjectID)) &&
		(len(f.NetworkIDs) == 0 || slices.Contains(f.NetworkIDs, subnet.NetworkID)) &&
		(len(f.CIDRs) == 0 || slices.Contains(f.CIDRs, subnet.CIDR)) &&
		gatewayMatches &&
		(len(f.DHCPStates) == 0 || slices.Contains(f.DHCPStates, subnet.EnableDHCP)) &&
		f.Tags.matches(subnet.Tags)
}

// ListSubnets returns the matching subnets visible to the project ordered by ID.
func (s *Service) ListSubnets(projectID string, filter SubnetListFilter) []domain.Subnet {
	return s.ListSubnetsPage(projectID, filter, SubnetPageOptions{}).Items
}

func (s *Service) ListSubnetsPage(
	projectID string, filter SubnetListFilter, options SubnetPageOptions,
) Page[domain.Subnet] {
	subnets := []domain.Subnet{}
	var marker *domain.Subnet
	s.mu.RLock()
	if options.Limit > 0 && options.Marker != "" {
		if subnet, exists := s.subnets[options.Marker]; exists && (filter.AllProjects || s.visibleSubnet(subnet, projectID)) {
			marker = &subnet
		}
	}
	for _, subnet := range s.subnets {
		if (filter.AllProjects || s.visibleSubnet(subnet, projectID)) && filter.matches(subnet) &&
			(len(filter.External) == 0 || s.networks[subnet.NetworkID].External == filter.External[0]) &&
			(len(filter.Shared) == 0 || filter.Shared[0] == s.networkSharedWith(subnet.NetworkID, projectID)) {
			subnets = append(subnets, copySubnet(subnet))
		}
	}
	s.mu.RUnlock()

	return paginate(subnets, options.PageOptions, marker, subnetSortFields,
		func(subnet domain.Subnet) string { return subnet.ID },
	)
}

func copySubnet(subnet domain.Subnet) domain.Subnet {
	subnet.DNSNameservers = slices.Clone(subnet.DNSNameservers)
	subnet.HostRoutes = slices.Clone(subnet.HostRoutes)
	subnet.AllocationPools = slices.Clone(subnet.AllocationPools)
	subnet.Tags = slices.Clone(subnet.Tags)
	subnet.ServiceTypes = slices.Clone(subnet.ServiceTypes)
	return subnet
}

func (s *Service) DeleteSubnet(projectID, subnetID string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	subnet, err := s.ownedSubnet(projectID, subnetID)
	if err != nil {
		return err
	}
	for _, port := range s.ports {
		if port.UsesSubnet(subnetID) &&
			(!isAutoAddressSubnet(subnet) && !slices.Contains(autoDeletePortOwners, port.DeviceOwner) ||
				slices.Contains(routerInterfaceOwners, port.DeviceOwner)) {
			return ErrSubnetInUse
		}
		if port.UsesSubnet(subnetID) && subnet.SegmentID != "" && isAutoAddressSubnet(subnet) &&
			!slices.ContainsFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool { return fixedIP.SubnetID != subnetID }) {
			return ErrSubnetInUse
		}
	}
	if err := checkRevision(ifMatch, subnet.StandardAttributes); err != nil {
		return err
	}
	s.removeSubnetAddressesLocked(subnetID)
	network := s.networks[subnet.NetworkID]
	network.SubnetIDs = slices.DeleteFunc(network.SubnetIDs, func(id string) bool { return id == subnetID })
	s.revise(&network.StandardAttributes)
	s.networks[network.ID] = network
	delete(s.subnets, subnetID)
	if subnet.SegmentID != "" {
		s.refreshPeerHostRoutesLocked(network.ID, subnet.CIDR)
	}
	return nil
}

type subnetCore struct {
	name, description string
	enableDHCP        bool
	gateway           netip.Addr
	dnsPublishFixedIP bool
	segmentID         string
}

func subnetCoreAttributes(subnet domain.Subnet) subnetCore {
	return subnetCore{
		name: subnet.Name, description: subnet.Description, enableDHCP: subnet.EnableDHCP, gateway: subnet.Gateway,
		dnsPublishFixedIP: subnet.DNSPublishFixedIP, segmentID: subnet.SegmentID,
	}
}
