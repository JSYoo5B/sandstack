package network

import (
	"net/netip"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// AvailableNetworks returns the networks that the project owns or that are shared
// with it, external ones included, ordered by ID.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L417-L457
func (s *Service) AvailableNetworks(projectID string) []domain.Network {
	s.mu.RLock()
	defer s.mu.RUnlock()

	networks := []domain.Network{}
	for _, network := range s.networks {
		if network.ProjectID == projectID || s.networkSharedWith(network.ID, projectID) {
			networks = append(networks, snapshot(network))
		}
	}
	slices.SortFunc(networks, func(a, b domain.Network) int { return strings.Compare(a.ID, b.ID) })
	return networks
}

// CreateDevicePort creates a port bound to a device. A nil address selects
// the next free address and nil groups select the project's default group.
// An administrator may use a network not shared with the port's project.
func (s *Service) CreateDevicePort(
	caller Caller, networkID string,
	address *netip.Addr,
	securityGroups *[]string,
	deviceID, deviceOwner string,
) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	port, err := s.createPortLocked(caller.ProjectID, networkID, PortCreate{
		Address: address, SecurityGroups: securityGroups, AllocationOwner: deviceOwner,
		Admin: caller.Admin, AnyNetwork: caller.Admin,
	})
	if err != nil {
		return domain.Port{}, err
	}
	stored := s.ports[port.ID]
	stored.DeviceID = deviceID
	stored.DeviceOwner = deviceOwner
	bindDeviceHost(&stored, deviceOwner)
	if err := s.bindPortHostLocked(&stored, ""); err != nil {
		s.deletePort(port.ID)
		return domain.Port{}, err
	}
	s.revise(&stored.StandardAttributes)
	s.ports[port.ID] = stored
	return clonePort(stored), nil
}

// BindPort binds an unbound port to a device.
func (s *Service) BindPort(projectID, portID, deviceID, deviceOwner string) (domain.Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, ok := s.ports[portID]
	if !ok || port.ProjectID != projectID {
		return domain.Port{}, ErrPortNotFound
	}
	if port.DeviceID != "" {
		return domain.Port{}, ErrPortInUse
	}
	if port.ActiveBindingDeleted {
		return domain.Port{}, ErrPortNotFound
	}
	port.DeviceID = deviceID
	port.DeviceOwner = deviceOwner
	oldHost := port.Binding.Host
	bindDeviceHost(&port, deviceOwner)
	if err := s.bindPortHostLocked(&port, oldHost); err != nil {
		return domain.Port{}, err
	}
	s.revise(&port.StandardAttributes)
	before := s.ports[portID]
	s.ports[portID] = port
	s.replugTrunk(before)
	return clonePort(port), nil
}

// UnbindPort clears the device binding when the port is still bound to the
// device. A port without an active binding keeps its device.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L1968-L1971
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L629-L698
func (s *Service) UnbindPort(projectID, portID, deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	port, ok := s.ports[portID]
	if !ok || port.ProjectID != projectID || port.ActiveBindingDeleted {
		return ErrPortNotFound
	}
	if port.DeviceID == deviceID {
		port.DeviceID = ""
		port.DeviceOwner = ""
		bindPortTo(&port, "")
		s.revise(&port.StandardAttributes)
		before := s.ports[portID]
		s.ports[portID] = port
		s.replugTrunk(before)
	}
	return nil
}

// DescribePort returns the port with its network name, floating addresses,
// and security group names.
func (s *Service) DescribePort(projectID, portID string) (domain.DeviceInterface, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	port, ok := s.ports[portID]
	if !ok || port.ProjectID != projectID {
		return domain.DeviceInterface{}, ErrPortNotFound
	}
	described := domain.DeviceInterface{
		Port:        clonePort(port),
		NetworkName: s.networks[port.NetworkID].Name,
	}
	floatingIPs := slices.SortedFunc(func(yield func(domain.FloatingIP) bool) {
		for _, floatingIP := range s.floatingIPs {
			if floatingIP.PortID == portID && !yield(floatingIP) {
				return
			}
		}
	}, func(a, b domain.FloatingIP) int { return a.FloatingAddress.Compare(b.FloatingAddress) })
	for _, floatingIP := range floatingIPs {
		described.FloatingAddresses = append(described.FloatingAddresses, floatingIP.FloatingAddress)
	}
	for _, groupID := range port.SecurityGroups {
		name := s.securityGroups[groupID].Name
		if name == "" {
			name = groupID
		}
		described.SecurityGroupNames = append(described.SecurityGroupNames, name)
	}
	return described, nil
}

func (s *Service) SetPortSecurityGroups(
	projectID, portID string, groupIDs []string, anyProject bool,
) (domain.Port, error) {
	groups := slices.Clone(groupIDs)
	return s.UpdatePort(projectID, portID, PortUpdate{SecurityGroups: &groups, AnyProject: anyProject})
}

func (s *Service) DevicePorts(projectID, deviceID string) []domain.Port {
	return s.ListPorts(projectID, PortListFilter{DeviceIDs: []string{deviceID}})
}
