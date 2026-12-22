package network

import (
	"net/netip"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// VisibleNetwork returns a network the caller can read. An administrator
// reads every project's network.
//
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py#L194-L206
func (s *Service) VisibleNetwork(caller Caller, networkID string) (domain.Network, error) {
	if !caller.Admin {
		return s.Get(caller.ProjectID, networkID)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	network, ok := s.networks[networkID]
	if !ok {
		return domain.Network{}, ErrNetworkNotFound
	}
	return snapshot(network), nil
}

// VisiblePort returns a port the caller can read: any port for an
// administrator, otherwise its own and those on its networks.
//
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py#L380-L396
func (s *Service) VisiblePort(caller Caller, portID string) (domain.Port, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	port, ok := s.ports[portID]
	if !ok || !s.portVisibleLocked(caller, port) {
		return domain.Port{}, ErrPortNotFound
	}
	return clonePort(port), nil
}

func (s *Service) portVisibleLocked(caller Caller, port domain.Port) bool {
	return caller.Admin || port.ProjectID == caller.ProjectID ||
		s.networks[port.NetworkID].ProjectID == caller.ProjectID
}

// AddressDevice returns the device of the visible port holding the address.
func (s *Service) AddressDevice(caller Caller, networkID string, address netip.Addr) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, port := range s.ports {
		if port.NetworkID == networkID && port.HasFixedIP(address) && s.portVisibleLocked(caller, port) {
			return port.DeviceID, true
		}
	}
	return "", false
}
