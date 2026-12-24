package network

import (
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// PortBindingUpdate holds the binding attributes a request changes.
type PortBindingUpdate struct {
	BindingHost    *string
	VNICType       *string
	BindingProfile *string
}

func (u PortBindingUpdate) apply(binding *domain.PortBinding) {
	if u.BindingHost != nil {
		binding.Host = *u.BindingHost
	}
	if u.VNICType != nil {
		binding.VNICType = *u.VNICType
	}
	if u.BindingProfile != nil {
		binding.Profile = *u.BindingProfile
	}
}

// bindDeviceHost binds a server's port to the compute host, as Nova does.
func bindDeviceHost(port *domain.Port, deviceOwner string) {
	if deviceOwner == domain.DeviceOwnerCompute {
		bindPortTo(port, domain.BindingHost)
	}
}

// RebindDevicePorts moves the binding of a server's ports to the host in port
// ID order and keeps the device on them. An empty host unbinds them. Neutron
// refuses to update a port without an active binding: Nova skips it when it
// unbinds the ports and stops there when it binds them.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L604-L698
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L3773-L3897
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L1968-L1971
func (s *Service) RebindDevicePorts(projectID, deviceID, host string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, id := range slices.Sorted(maps.Keys(s.ports)) {
		port := s.ports[id]
		if port.ProjectID != projectID || port.DeviceID != deviceID {
			continue
		}
		if port.ActiveBindingDeleted {
			if host == "" {
				continue
			}
			return ErrPortNotFound
		}
		if port.Binding.Host == host && (host == "" || port.Binding.VIFType() != domain.VIFTypeUnbound) {
			continue
		}
		bindPortTo(&port, host)
		s.revise(&port.StandardAttributes)
		before := s.ports[id]
		s.ports[id] = port
		s.replugTrunk(before)
	}
	return nil
}
