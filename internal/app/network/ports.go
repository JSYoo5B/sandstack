package network

import (
	"cmp"
	"errors"
	"net/netip"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrPortNotFound            = errors.New("port not found")
	ErrPortInvalidSubnet       = errors.New("port subnet does not belong to the network")
	ErrPortIPExhausted         = domain.ErrPortIPExhausted
	ErrServicePortInUse        = errors.New("port is managed by a network service")
	ErrPortInvalidIPForNetwork = errors.New("port address is not usable on a subnet of the network")
	ErrPortInvalidIPForSubnet  = errors.New("port address is not usable on the specified subnet")
	ErrPortIPAlreadyAllocated  = domain.ErrPortIPAlreadyAllocated
)

type PortCreate struct {
	Name             string
	Description      string
	AdminDown        bool
	MACAddress       *string
	SubnetID         *string
	Address          *netip.Addr
	FixedIPs         *[]FixedIPRequest
	SecurityGroups   *[]string
	Security         PortSecurity
	Tags             []string
	ExtraDHCPOptions []ExtraDHCPOptionChange
	Binding          domain.PortBinding
	DeviceID         string
	DeviceOwner      string
	Admin            bool
	AllocationOwner  string
	QoS              *QoSAttachment
	AnyNetwork       bool
}

func (s *Service) CreatePort(
	projectID, networkID, name string,
	adminDown bool,
	subnetID *string,
) (domain.Port, error) {
	return s.CreatePortWithOptions(projectID, networkID, name, adminDown, subnetID, nil, nil)
}

func (s *Service) CreatePortWithFixedIP(
	projectID, networkID, name string,
	adminDown bool,
	subnetID *string,
	address netip.Addr,
) (domain.Port, error) {
	return s.CreatePortWithOptions(projectID, networkID, name, adminDown, subnetID, &address, nil)
}

func (s *Service) CreatePortWithOptions(
	projectID, networkID, name string,
	adminDown bool,
	subnetID *string,
	address *netip.Addr,
	securityGroups *[]string,
) (domain.Port, error) {
	return s.CreatePortWithSecurity(
		projectID, networkID, name, adminDown,
		subnetID, address, securityGroups, PortSecurity{},
	)
}

func (s *Service) CreatePortWithSecurity(
	projectID, networkID, name string,
	adminDown bool,
	subnetID *string,
	address *netip.Addr,
	securityGroups *[]string,
	security PortSecurity,
) (domain.Port, error) {
	return s.CreatePortWithRequest(projectID, networkID, PortCreate{
		Name: name, AdminDown: adminDown, SubnetID: subnetID, Address: address,
		SecurityGroups: securityGroups, Security: security,
	})
}

func (s *Service) CreatePortWithRequest(
	projectID, networkID string,
	request PortCreate,
) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createPortLocked(projectID, networkID, request)
}

func (s *Service) createPortLocked(
	projectID, networkID string,
	request PortCreate,
) (domain.Port, error) {
	if err := s.checkPortQuotaLocked(projectID); err != nil {
		return domain.Port{}, err
	}

	network, ok := s.networks[networkID]
	if !ok || (!request.AnyNetwork && network.ProjectID != projectID && !s.networkSharedWith(networkID, projectID)) {
		return domain.Port{}, ErrNetworkNotFound
	}
	if request.MACAddress != nil && !request.AnyNetwork && network.ProjectID != projectID {
		return domain.Port{}, ErrPortMACAddressForbidden
	}
	if request.DeviceOwner != "" {
		if err := s.checkRouterDeviceID(projectID, request.DeviceID, request.DeviceOwner, request.Admin); err != nil {
			return domain.Port{}, err
		}
	}
	if _, err := s.ensureDefaultSecurityGroup(projectID); err != nil {
		return domain.Port{}, err
	}
	if request.MACAddress != nil && *request.MACAddress != "" {
		for _, port := range s.ports {
			if port.NetworkID == networkID && port.MACAddress == *request.MACAddress {
				return domain.Port{}, &PortMACAddressInUseError{
					MACAddress: *request.MACAddress, NetworkID: networkID,
				}
			}
		}
	}
	scope := projectID
	if request.AnyNetwork {
		scope = ""
	}
	network = s.scopedSubnetsLocked(network, scope)
	if err := s.checkRequestedSubnetsScope(network, scope, request); err != nil {
		return domain.Port{}, err
	}
	fixedIPs, allocation, err := s.createPortFixedIPs(network, request)
	if err != nil {
		return domain.Port{}, err
	}
	usedMACs := make(map[string]bool)
	for _, port := range s.ports {
		if port.NetworkID == networkID {
			usedMACs[port.MACAddress] = true
		}
	}
	enabled := !network.PortSecurityDisabled
	if request.Security.Enabled != nil {
		enabled = *request.Security.Enabled
	}
	if strings.HasPrefix(request.DeviceOwner, networkDeviceOwnerPrefix) {
		enabled = false
	}
	if err := checkCreatePortSecurity(enabled, request.Security, request.SecurityGroups); err != nil {
		return domain.Port{}, err
	}
	securityGroups := request.SecurityGroups
	if !enabled && securityGroups == nil {
		securityGroups = &[]string{}
	}
	groupIDs, err := s.portSecurityGroups(projectID, securityGroups, request.Admin)
	if err != nil {
		return domain.Port{}, err
	}
	var pairs []domain.AddressPair
	if request.Security.AllowedAddressPairs != nil {
		pairs = *request.Security.AllowedAddressPairs
	}
	var requestedMAC string
	if request.MACAddress != nil {
		requestedMAC = *request.MACAddress
	}
	prepared := domain.Port{
		NetworkID:            networkID,
		MACAddress:           requestedMAC,
		ProjectID:            projectID,
		Name:                 request.Name,
		Description:          request.Description,
		AdminDown:            request.AdminDown,
		DeviceID:             request.DeviceID,
		DeviceOwner:          request.DeviceOwner,
		SecurityGroups:       groupIDs,
		PortSecurityDisabled: !enabled,
		AllowedAddressPairs:  pairs,
		Tags:                 normalizeTags(request.Tags),
		Binding:              request.Binding,
		IPAllocation:         allocation,
	}
	prepared.SetFixedIPs(fixedIPs)
	prepared.DeviceOwner = cmp.Or(request.AllocationOwner, request.DeviceOwner)
	var requests []FixedIPRequest
	if request.FixedIPs != nil {
		requests = *request.FixedIPs
	}
	port, err := s.preparePort(scope, prepared, usedMACs, requests...)
	if err != nil {
		return domain.Port{}, err
	}
	port.DeviceOwner = request.DeviceOwner
	port.ExtraDHCPOptions, err = createExtraDHCPOptions(request.ExtraDHCPOptions)
	if err != nil {
		return domain.Port{}, err
	}
	if err := s.checkQoSAttachment("", request.QoS); err != nil {
		return domain.Port{}, err
	}
	port.QoSPolicyID = request.QoS.apply("")
	effective := cmp.Or(port.QoSPolicyID, s.networks[port.NetworkID].QoSPolicyID)
	if err := checkQoSPortSupport(s.qosPolicies[effective], port); err != nil {
		return domain.Port{}, err
	}
	if err := fitsText(port.Binding.Host, maximumBindingHost); err != nil {
		return domain.Port{}, err
	}
	return s.publishPort(port), nil
}

func (s *Service) createPortFixedIPs(
	network domain.Network, request PortCreate,
) ([]domain.FixedIP, string, error) {
	var requests []FixedIPRequest
	configured := request.FixedIPs != nil || request.SubnetID != nil || request.Address != nil
	switch {
	case request.FixedIPs != nil:
		requests = *request.FixedIPs
	case configured:
		var single FixedIPRequest
		if request.SubnetID != nil {
			single.SubnetID = *request.SubnetID
		}
		if request.Address != nil {
			single.Address = *request.Address
		}
		requests = []FixedIPRequest{single}
	}
	network, deferred, err := s.candidateSubnetsLocked(network,
		cmp.Or(request.AllocationOwner, request.DeviceOwner), request.Binding.Host, requests, configured)
	if err != nil {
		return nil, "", err
	}
	allocation := ""
	if deferred {
		allocation = domain.IPAllocationDeferred
	}
	if request.FixedIPs != nil {
		if len(*request.FixedIPs) == 0 {
			allocation = domain.IPAllocationNone
		}
		fixedIPs, err := s.allocatePortFixedIPs(
			network, "", "", cmp.Or(request.AllocationOwner, request.DeviceOwner), nil, *request.FixedIPs)
		return fixedIPs, allocation, err
	}
	if !configured {
		fixedIPs, err := s.automaticPortFixedIPs(network)
		return fixedIPs, allocation, err
	}
	subnet, err := s.selectPortSubnet(network, request.SubnetID, request.Address)
	if err != nil || subnet.ID == "" {
		return nil, allocation, err
	}
	if request.Address == nil && isAutoAddressSubnet(subnet) &&
		!takesNoAutomaticAddress(cmp.Or(request.AllocationOwner, request.DeviceOwner)) {
		return nil, allocation, nil
	}
	address, err := selectPortAddress(subnet, request.Address, s.usedSubnetAddresses(subnet.ID, ""))
	if err != nil {
		return nil, "", err
	}
	return []domain.FixedIP{{SubnetID: subnet.ID, Address: address}}, allocation, nil
}

func (s *Service) checkRequestedSubnetsScope(network domain.Network, scope string, request PortCreate) error {
	if scope == "" || request.FixedIPs == nil || len(network.SubnetIDs) == 0 {
		return nil
	}
	for _, fixedIP := range *request.FixedIPs {
		subnet, ok := s.subnets[fixedIP.SubnetID]
		if ok && !s.subnetInScope(subnet, scope) {
			return &FixedIPSubnetNotFoundError{SubnetID: fixedIP.SubnetID}
		}
	}
	return nil
}

// createPort prepares and publishes internal ports with the service write lock held.
func (s *Service) createPort(port domain.Port, usedMACs map[string]bool) (domain.Port, error) {
	prepared, err := s.preparePort("", port, usedMACs)
	if err != nil {
		return domain.Port{}, err
	}
	return s.publishPort(prepared), nil
}

// preparePort reserves the opaque ID and resolves the final MAC and address
// pairs without publishing a port, lease or standard attributes.
func (s *Service) preparePort(
	scope string, port domain.Port, usedMACs map[string]bool, requests ...FixedIPRequest,
) (domain.Port, error) {
	id, err := s.allocateID(func(id string) bool { return port.MACAddress != "" || !usedMACs[portMAC(id)] })
	if err != nil {
		return domain.Port{}, err
	}
	port.ID = id
	if port.MACAddress == "" {
		port.MACAddress = portMAC(id)
	}
	automatic, err := s.automaticAddresses(scope, port, requests...)
	if err != nil {
		return domain.Port{}, err
	}
	if err := checkAutomaticAddresses(port.FixedIPs(), automatic); err != nil {
		return domain.Port{}, err
	}
	for _, fixedIP := range port.FixedIPs() {
		if _, ok := automatic[fixedIP.SubnetID]; ok {
			return domain.Port{}, &PortIPAllocatedError{Address: fixedIP.Address, SubnetID: fixedIP.SubnetID}
		}
	}
	s.setAutomaticAddresses(&port, automatic)
	port.AllowedAddressPairs, err = resolveAddressPairs(port.AllowedAddressPairs, port.MACAddress)
	if err != nil {
		return domain.Port{}, err
	}
	return port, nil
}

// publishPort is called only after every port extension has been validated.
func (s *Service) publishPort(port domain.Port) domain.Port {
	port.StandardAttributes = s.newStandardAttributes(1)
	if port.Status() == "ACTIVE" {
		s.revise(&port.StandardAttributes)
	}
	s.ports[port.ID] = port
	if port.DeviceID != reservedDHCPPortDevice {
		s.scheduleDHCPLocked(port.NetworkID)
	}
	return clonePort(port)
}

func (s *Service) GetPort(projectID, portID string) (domain.Port, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	port, ok := s.ports[portID]
	if !ok || port.ProjectID != projectID {
		return domain.Port{}, ErrPortNotFound
	}
	return clonePort(port), nil
}

func clonePort(port domain.Port) domain.Port {
	port.SecurityGroups = slices.Clone(port.SecurityGroups)
	port.AllowedAddressPairs = slices.Clone(port.AllowedAddressPairs)
	port.Tags = slices.Clone(port.Tags)
	port.ExtraDHCPOptions = slices.Clone(port.ExtraDHCPOptions)
	port.ExtraFixedIPs = slices.Clone(port.ExtraFixedIPs)
	port.InactiveBindings = slices.Clone(port.InactiveBindings)
	return port
}

type PortListFilter struct {
	BindingHosts           []string
	IPAllocations          []string
	IDs                    []string
	Names                  []string
	Descriptions           []string
	Revisions              RevisionFilter
	Statuses               []string
	MACAddresses           []string
	SecurityGroupIDs       []string
	ProjectIDs             []string
	TenantIDs              []string
	AdminStates            []bool
	NetworkIDs             []string
	DeviceIDs              []string
	DeviceOwners           []string
	FixedAddresses         []string
	FixedAddressSubstrings []string
	FixedSubnetIDs         []string
	Tags                   TagFilter
	AllProjects            bool
}

func (f PortListFilter) matches(port domain.Port) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, port.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, port.Name)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, port.Description)) &&
		f.Revisions.matches(port.StandardAttributes) &&
		(len(f.Statuses) == 0 || slices.Contains(f.Statuses, port.Status())) &&
		(len(f.MACAddresses) == 0 || slices.Contains(f.MACAddresses, port.MACAddress)) &&
		(len(f.SecurityGroupIDs) == 0 || slices.ContainsFunc(port.SecurityGroups, func(groupID string) bool {
			return slices.Contains(f.SecurityGroupIDs, groupID)
		})) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, port.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, port.ProjectID)) &&
		(len(f.AdminStates) == 0 || slices.Contains(f.AdminStates, !port.AdminDown)) &&
		(len(f.NetworkIDs) == 0 || slices.Contains(f.NetworkIDs, port.NetworkID)) &&
		(len(f.DeviceIDs) == 0 || slices.Contains(f.DeviceIDs, port.DeviceID)) &&
		(len(f.DeviceOwners) == 0 || slices.Contains(f.DeviceOwners, port.DeviceOwner)) &&
		(len(f.FixedAddresses) == 0 || slices.ContainsFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool {
			return slices.Contains(f.FixedAddresses, fixedIP.Address.String())
		})) &&
		matchesPortAddressSubstrings(port, f.FixedAddressSubstrings) &&
		(len(f.FixedSubnetIDs) == 0 || slices.ContainsFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool {
			return slices.Contains(f.FixedSubnetIDs, fixedIP.SubnetID)
		})) &&
		(len(f.BindingHosts) == 0 || slices.ContainsFunc(hostBindings(port), func(binding HostBinding) bool {
			return slices.Contains(f.BindingHosts, binding.Host)
		})) &&
		(len(f.IPAllocations) == 0 || slices.Contains(f.IPAllocations,
			cmp.Or(port.IPAllocation, domain.IPAllocationImmediate))) &&
		f.Tags.matches(port.Tags)
}

func (s *Service) DeletePort(projectID, portID string, ifMatch ...*RevisionMatch) error {
	return s.DeletePortSeeingFloatingIPs("", projectID, portID, ifMatch...)
}

func (s *Service) DeletePortSeeingFloatingIPs(
	floatingIPProjectID, projectID, portID string, ifMatch ...*RevisionMatch,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, ok := s.ports[portID]
	if !ok || port.ProjectID != projectID {
		return ErrPortNotFound
	}
	if err := s.checkServicePortDeletion(port); err != nil {
		return err
	}
	if err := s.trunkPortDeletion(portID); err != nil {
		return err
	}
	if err := s.checkPortFloatingIPsVisible(floatingIPProjectID, portID); err != nil {
		return err
	}
	if err := checkRevision(ifMatch, port.StandardAttributes); err != nil {
		return err
	}
	s.disassociatePortFloatingIPs(portID)
	s.deletePort(portID)
	return nil
}
