package network

import (
	"errors"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrPortSecurityRequired         = errors.New("Port security must be enabled and port must have an IP address in order to use security groups.")
	ErrPortFixedIPUpdateWithoutKeys = errors.New("a fixed_ips update entry has neither subnet_id nor ip_address")
)

type PortUpdate struct {
	Name                *string
	Description         *string
	AdminStateUp        *bool
	MACAddress          *string
	FixedIPs            *[]FixedIPRequest
	SecurityGroups      *[]string
	PortSecurityEnabled *bool
	QoS                 *QoSAttachment
	AllowedAddressPairs *[]domain.AddressPair
	ExtraDHCPOptions    []ExtraDHCPOptionChange
	IfMatch             *RevisionMatch
	PortBindingUpdate
	DeviceID            *string
	DeviceOwner         *string
	Admin               bool
	AnyProject          bool
	SubnetScope         string
	FloatingIPProjectID string
}

// UpdatePort is the internal update path and does not consume client faults.
func (s *Service) UpdatePort(projectID, portID string, changes PortUpdate) (domain.Port, error) {
	return s.updatePort(projectID, portID, changes, PortMACUpdateAccess{}, false)
}

// UpdatePortWithMACAccess is the client update path, including one-shot failures.
func (s *Service) UpdatePortWithMACAccess(
	projectID, portID string, changes PortUpdate, access PortMACUpdateAccess,
) (domain.Port, error) {
	return s.updatePort(projectID, portID, changes, access, true)
}

func (s *Service) updatePort(
	projectID, portID string, changes PortUpdate, access PortMACUpdateAccess, faultEligible bool,
) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, ok := s.ports[portID]
	if !ok || port.ProjectID != projectID || port.ActiveBindingDeleted {
		return domain.Port{}, ErrPortNotFound
	}
	owned := port
	if changes.DeviceOwner != nil && *changes.DeviceOwner != "" {
		owned.DeviceOwner = *changes.DeviceOwner
	}
	accessErr := s.checkPortMACUpdateAccess(owned, changes.MACAddress, access)
	if errors.Is(accessErr, ErrPortMACUpdateForbidden) {
		return domain.Port{}, accessErr
	}
	if err := s.checkL3FixedIPsUpdate(port, changes); err != nil {
		return domain.Port{}, err
	}
	if err := s.checkPortDeviceUpdate(port, changes); err != nil {
		return domain.Port{}, err
	}
	if err := checkBoundPortVNIC(port, changes.VNICType); err != nil {
		return domain.Port{}, err
	}
	if err := s.checkBoundPortMAC(owned, changes.MACAddress); err != nil {
		return domain.Port{}, err
	}
	if accessErr != nil {
		return domain.Port{}, accessErr
	}
	original := clonePort(port)
	if changes.FixedIPs != nil {
		requests, deletedSubnets, err := splitDeletedSubnets(*changes.FixedIPs)
		if err != nil {
			return domain.Port{}, err
		}
		host := port.Binding.Host
		if changes.BindingHost != nil {
			host = *changes.BindingHost
		}
		network, _, err := s.candidateSubnetsLocked(
			s.scopedSubnetsLocked(s.networks[port.NetworkID], changes.SubnetScope),
			port.DeviceOwner, host, requests, true)
		if err != nil {
			return domain.Port{}, err
		}
		fixedIPs, err := s.allocatePortFixedIPs(
			network, changes.SubnetScope, port.ID, s.ports[port.ID].DeviceOwner, port.FixedIPs(), requests)
		if err != nil {
			return domain.Port{}, err
		}
		port.SetFixedIPs(fixedIPs)
		automatic, err := s.automaticAddresses(changes.SubnetScope, port, requests...)
		if err != nil {
			return domain.Port{}, err
		}
		s.releaseDelegatedAddresses(automatic, original.FixedIPs(), requests)
		for _, subnetID := range deletedSubnets {
			if original.UsesSubnet(subnetID) {
				delete(automatic, subnetID)
			}
		}
		if err := checkAutomaticAddresses(fixedIPs, automatic); err != nil {
			return domain.Port{}, err
		}
		s.setAutomaticAddresses(&port, automatic)
	}
	if changes.MACAddress != nil {
		mac, err := s.updatedPortMACAddress(port, *changes.MACAddress)
		if err != nil {
			return domain.Port{}, err
		}
		if mac != port.MACAddress {
			port.MACAddress = mac
			automatic, err := s.automaticAddresses("", port)
			if err != nil {
				return domain.Port{}, err
			}
			s.setAutomaticAddresses(&port, automatic)
		}
	}
	if err := checkRevision([]*RevisionMatch{changes.IfMatch}, original.StandardAttributes); err != nil {
		return domain.Port{}, err
	}
	if err := checkUpdatePortSecurity(port, changes); err != nil {
		return domain.Port{}, err
	}
	if changes.AllowedAddressPairs != nil {
		pairs, err := resolveAddressPairs(*changes.AllowedAddressPairs, port.MACAddress)
		if err != nil {
			return domain.Port{}, err
		}
		port.AllowedAddressPairs = pairs
	}
	if changes.SecurityGroups != nil {
		groupIDs, err := s.portSecurityGroups(port.ProjectID, changes.SecurityGroups, changes.AnyProject)
		if err != nil {
			return domain.Port{}, err
		}
		port.SecurityGroups = groupIDs
	}
	changes.PortBindingUpdate.apply(&port.Binding)
	if err := fitsText(port.Binding.Host, maximumBindingHost); err != nil {
		return domain.Port{}, err
	}
	port.Binding.Rebind(port.Binding != original.Binding)
	if port.Binding.Host != original.Binding.Host && hasInactiveBinding(port, port.Binding.Host) {
		return domain.Port{}, ErrPortBindingState
	}
	if changes.Name != nil {
		port.Name = *changes.Name
	}
	if changes.Description != nil {
		port.Description = *changes.Description
	}
	if changes.AdminStateUp != nil {
		port.AdminDown = !*changes.AdminStateUp
	}
	if changes.DeviceID != nil {
		port.DeviceID = *changes.DeviceID
	}
	if changes.DeviceOwner != nil {
		port.DeviceOwner = *changes.DeviceOwner
	}
	if changes.PortSecurityEnabled != nil {
		port.PortSecurityDisabled = !*changes.PortSecurityEnabled
	}
	if changes.FixedIPs == nil {
		if err := s.bindPortHostLocked(&port, original.Binding.Host); err != nil {
			return domain.Port{}, err
		}
	}
	options, optionsChanged, err := updateExtraDHCPOptions(port.ExtraDHCPOptions, changes.ExtraDHCPOptions)
	if err != nil {
		return domain.Port{}, err
	}
	port.ExtraDHCPOptions = options
	if err := s.checkQoSAttachment(port.QoSPolicyID, changes.QoS); err != nil {
		return domain.Port{}, err
	}
	port.QoSPolicyID = changes.QoS.apply(port.QoSPolicyID)
	if port.QoSPolicyID != original.QoSPolicyID {
		if err := checkQoSPortSupport(s.qosPolicies[port.QoSPolicyID], port); err != nil {
			return domain.Port{}, err
		}
	}
	if faultEligible {
		if _, pending := s.portUpdateUnavailable[portID]; pending {
			delete(s.portUpdateUnavailable, portID)
			return domain.Port{}, ErrPortUpdateUnavailable
		}
	}
	if optionsChanged {
		s.revise(&port.StandardAttributes)
	} else {
		s.reviseIfChanged(original, port, &port.StandardAttributes)
	}
	before := s.ports[portID]
	s.ports[portID] = port
	if changes.FixedIPs != nil {
		s.followRouterGatewayPort(port)
	}
	if changes.FixedIPs != nil && !strings.HasPrefix(port.DeviceOwner, domain.DeviceOwnerFloatingIP) &&
		slices.ContainsFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool { return fixedIP.Address.Is4() }) {
		s.removePortForwardings(portID, port.FixedIPs())
		port = s.ports[portID]
	}
	s.replugTrunk(before)
	return clonePort(port), nil
}

type PortFloatingFixedIPError struct{ PortID string }

func (e PortFloatingFixedIPError) Error() string {
	return "Bad port request: Cannot update the fixed_ips of the port " + e.PortID +
		", because its original fixed_ip has been associated to a floating ip."
}

type RouterPortWithoutAddressError struct{ PortID string }

func (e RouterPortWithoutAddressError) Error() string {
	return "Port " + e.PortID + " cannot be deleted directly via the port API: Router port must have at least one IP."
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1813-L1826
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/ovn_l3/plugin.py#L472-L499
func (s *Service) checkL3FixedIPsUpdate(port domain.Port, changes PortUpdate) error {
	if changes.FixedIPs == nil {
		return nil
	}
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.PortID != port.ID ||
			changes.FloatingIPProjectID != "" && floatingIP.ProjectID != changes.FloatingIPProjectID {
			continue
		}
		if !slices.ContainsFunc(*changes.FixedIPs, func(request FixedIPRequest) bool {
			return request.Address == floatingIP.FixedIP
		}) {
			return PortFloatingFixedIPError{PortID: port.ID}
		}
	}
	if len(*changes.FixedIPs) > 0 || port.DeviceOwner != domain.DeviceOwnerRouterGateway &&
		!slices.Contains(routerInterfaceOwners, port.DeviceOwner) &&
		port.DeviceOwner != "network:router_centralized_snat" {
		return nil
	}
	router, found := s.routers[port.DeviceID]
	if !found {
		return refuseRouter(ErrRouterNotFound, "Router %s could not be found", port.DeviceID)
	}
	if router.FlavorID == nil {
		return RouterPortWithoutAddressError{PortID: port.ID}
	}
	return nil
}

type BoundPortVNICError struct{ PortID, NetworkID, DeviceID string }

func (e *BoundPortVNICError) Error() string {
	return "Unable to complete operation on port " + e.PortID + " for network " + e.NetworkID +
		". Port already has an attached device " + e.DeviceID + "."
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L1968-L1990
func checkBoundPortVNIC(port domain.Port, requested *string) error {
	if requested == nil || *requested == port.Binding.VNIC() || port.Binding.VIFType() == domain.VIFTypeUnbound {
		return nil
	}
	return &BoundPortVNICError{PortID: port.ID, NetworkID: port.NetworkID, DeviceID: port.DeviceID}
}
