package network

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// replugTrunk wires or unwires the subports after a change to the trunk's
// parent port, as the Open vSwitch trunk driver does.
func (s *Service) replugTrunk(parentID string) {
	id, found := s.parentPortTrunk(parentID)
	if !found {
		return
	}
	trunk := s.trunks[id]
	switch {
	case !s.ports[parentID].Plugged():
		trunk.Status = domain.TrunkStatusDown
		for _, subPort := range trunk.SubPorts {
			s.unwireSubPort(subPort.PortID)
		}
	case trunk.Status == domain.TrunkStatusDown:
		trunk.Status = s.wireSubPorts(trunk.PortID, trunk.SubPorts)
	}
	s.trunks[id] = trunk
}

// wireSubPorts binds the subports to the parent's host and returns the trunk
// status. A failed binding leaves the subports of this attempt unwired.
func (s *Service) wireSubPorts(parentID string, subPorts []domain.SubPort) string {
	host := s.ports[parentID].Binding.Host
	wired := slices.Clone(subPorts)
	for _, subPort := range wired {
		port := s.ports[subPort.PortID]
		if port.Binding.Host != host || port.DeviceOwner != domain.DeviceOwnerSubPort {
			port.Binding.Host = host
			port.DeviceOwner = domain.DeviceOwnerSubPort
			s.revise(&port.StandardAttributes)
			s.ports[port.ID] = port
		}
		if port.Binding.VIFType() == domain.VIFTypeBindingFailed {
			return domain.TrunkStatusError
		}
	}
	for _, subPort := range wired {
		port := s.ports[subPort.PortID]
		port.TrunkWired = true
		s.ports[port.ID] = port
	}
	return domain.TrunkStatusActive
}

func (s *Service) unwireSubPort(portID string) {
	port := s.ports[portID]
	port.TrunkWired = false
	s.ports[portID] = port
}
