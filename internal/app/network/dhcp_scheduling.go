package network

import (
	"errors"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrInvalidDHCPAgent        = errors.New("not a valid DHCP agent")
	ErrNetworkHosted           = errors.New("network is already hosted by the DHCP agent")
	ErrNetworkNotHostedByAgent = errors.New("network is not hosted by the DHCP agent")
)

// reservedDHCPPortDevice marks a port kept for a DHCP agent's next binding.
const reservedDHCPPortDevice = "reserved_dhcp_port"

// scheduleDHCPLocked binds an unhosted network to an enabled DHCP agent in one
// of its hinted zones. Neutron does this when a subnet or port is created.
func (s *Service) scheduleDHCPLocked(networkID string) {
	if _, hosted := s.dhcpBindings[networkID]; hosted {
		return
	}
	hints := s.networks[networkID].AvailabilityZoneHints
	for _, agent := range s.agents {
		if agent.Type == domain.AgentTypeDHCP && !agent.AdminDown &&
			(len(hints) == 0 || slices.Contains(hints, agent.AvailabilityZone)) {
			s.dhcpBindings[networkID] = agent.ID
			return
		}
	}
}

// resyncDHCPLocked models the agent's full synchronization, which also binds
// every unhosted network that has a subnet with DHCP enabled.
func (s *Service) resyncDHCPLocked() {
	for _, subnet := range s.subnets {
		if subnet.EnableDHCP {
			s.scheduleDHCPLocked(subnet.NetworkID)
		}
	}
}

func (s *Service) ListDHCPAgentNetworks(agentID string) ([]domain.Network, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	networks := []domain.Network{}
	hosted := false
	for networkID, hostID := range s.dhcpBindings {
		if hostID != agentID {
			continue
		}
		hosted = true
		if network, ok := s.networks[networkID]; ok {
			networks = append(networks, snapshot(network))
		}
	}
	if !hosted {
		if _, err := s.agentIndex(agentID); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(networks, func(a, b domain.Network) int { return strings.Compare(a.ID, b.ID) })
	return networks, nil
}

func (s *Service) AddNetworkToDHCPAgent(agentID, networkID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.networks[networkID]; !ok {
		return ErrNetworkNotFound
	}
	index, err := s.agentIndex(agentID)
	if err != nil {
		return err
	}
	if agent := s.agents[index]; agent.Type != domain.AgentTypeDHCP || agent.AdminDown {
		return ErrInvalidDHCPAgent
	}
	if s.dhcpBindings[networkID] == agentID {
		return ErrNetworkHosted
	}
	s.dhcpBindings[networkID] = agentID
	return nil
}

func (s *Service) RemoveNetworkFromDHCPAgent(agentID, networkID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.agentIndex(agentID); err != nil {
		return err
	}
	if s.dhcpBindings[networkID] != agentID {
		return ErrNetworkNotHostedByAgent
	}
	delete(s.dhcpBindings, networkID)
	return nil
}

// ListNetworkDHCPAgents answers an unknown network with no agents, as Neutron
// only reads the bindings.
func (s *Service) ListNetworkDHCPAgents(networkID string) []domain.Agent {
	s.mu.RLock()
	defer s.mu.RUnlock()

	agents := []domain.Agent{}
	if _, ok := s.networks[networkID]; !ok {
		return agents
	}
	if index, err := s.agentIndex(s.dhcpBindings[networkID]); err == nil {
		agents = append(agents, s.reportedAgent(s.agents[index]))
	}
	return agents
}

func (s *Service) unbindDHCPAgentLocked(agentID string) {
	maps.DeleteFunc(s.dhcpBindings, func(_, hostID string) bool { return hostID == agentID })
}
