package network

import domain "github.com/JSYoo5B/sandstack/internal/domain/network"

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
		port.Binding.Host = domain.BindingHost
	}
}

// RebindDevicePorts moves the binding of a server's ports to the host and keeps
// the device on them. An empty host unbinds them.
func (s *Service) RebindDevicePorts(projectID, deviceID, host string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for id, port := range s.ports {
		if port.ProjectID != projectID || port.DeviceID != deviceID || port.Binding.Host == host {
			continue
		}
		port.Binding.Host = host
		s.revise(&port.StandardAttributes)
		before := s.ports[id]
		s.ports[id] = port
		s.replugTrunk(before)
	}
}
