package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrAgentNotFound = errors.New("agent not found")

const (
	dhcpAgentID    = "00000000-0000-4000-8000-00000000d0c9"
	gatewayAgentID = "00000000-0000-4000-8000-0000000000f3"
)

type AgentUpdate struct {
	AdminStateUp   *bool
	Description    *string
	SetDescription bool
}

type AgentListFilter struct {
	IDs               []string
	Types             []string
	Binaries          []string
	Topics            []string
	Hosts             []string
	AvailabilityZones []string
	Descriptions      []string
	AdminStates       []bool
}

func (f AgentListFilter) matches(agent domain.Agent) bool {
	return matchesAny(f.IDs, agent.ID) && matchesAny(f.Types, agent.Type) &&
		matchesAny(f.Binaries, agent.Binary) && matchesAny(f.Topics, agent.Topic) &&
		matchesAny(f.Hosts, agent.Host) && matchesAny(f.AvailabilityZones, agent.AvailabilityZone) &&
		(len(f.Descriptions) == 0 ||
			(agent.Description != nil && slices.Contains(f.Descriptions, *agent.Description))) &&
		(len(f.AdminStates) == 0 || slices.Contains(f.AdminStates, !agent.AdminDown))
}

func (s *Service) restoreAgents() {
	now := s.timestamp()
	agent := func(id, agentType, binary, topic string, configurations map[string]any) domain.Agent {
		return domain.Agent{
			ID: id, Type: agentType, Binary: binary, Topic: topic, Host: domain.BindingHost,
			AvailabilityZone: domain.AgentAvailabilityZone, Configurations: configurations,
			CreatedAt: now, StartedAt: now,
		}
	}
	s.agents = []domain.Agent{
		agent(dhcpAgentID, domain.AgentTypeDHCP, "neutron-dhcp-agent", "dhcp_agent",
			map[string]any{"dhcp_driver": "neutron.agent.linux.dhcp.Dnsmasq"}),
		agent(gatewayAgentID, domain.AgentTypeOVNGateway, "ovn-controller", "n/a", map[string]any{
			"chassis_name": gatewayAgentID, "bridge-mappings": domain.PublicPhysicalNetwork + ":br-ex",
		}),
	}
	s.agents[1].Description = new(string)
	s.dhcpBindings = make(map[string]string)
	s.l3Bindings = make(map[string]map[string]int)
	for _, network := range s.networks {
		if len(network.SubnetIDs) > 0 {
			s.scheduleDHCPLocked(network.ID)
		}
	}
}

// reportedAgent stamps the heartbeat at read time, so fixture agents stay alive.
func (s *Service) reportedAgent(agent domain.Agent) domain.Agent {
	agent.HeartbeatAt = s.timestamp()
	return agent
}

func (s *Service) agentIndex(id string) (int, error) {
	index := slices.IndexFunc(s.agents, func(agent domain.Agent) bool { return agent.ID == id })
	if index < 0 {
		return 0, ErrAgentNotFound
	}
	return index, nil
}

func (s *Service) GetAgent(id string) (domain.Agent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	index, err := s.agentIndex(id)
	if err != nil {
		return domain.Agent{}, err
	}
	return s.reportedAgent(s.agents[index]), nil
}

func (s *Service) ListAgentsPage(filter AgentListFilter, options PageOptions) Page[domain.Agent] {
	s.mu.RLock()
	var marker *domain.Agent
	if index, err := s.agentIndex(options.Marker); err == nil && options.Limit > 0 {
		found := s.reportedAgent(s.agents[index])
		marker = &found
	}
	agents := []domain.Agent{}
	for _, agent := range s.agents {
		if filter.matches(agent) {
			agents = append(agents, s.reportedAgent(agent))
		}
	}
	s.mu.RUnlock()

	return paginate(agents, options, marker, agentSortFields,
		func(agent domain.Agent) string { return agent.ID })
}

// UpdateAgent refuses a revision constraint only when the request writes an
// attribute, because agents carry no revision number.
func (s *Service) UpdateAgent(id string, changes AgentUpdate, ifMatch ...*RevisionMatch) (domain.Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, err := s.agentIndex(id)
	if err != nil {
		return domain.Agent{}, err
	}
	if changes.AdminStateUp != nil || changes.SetDescription {
		if err := refuseRevision(ifMatch); err != nil {
			return domain.Agent{}, err
		}
	}
	agent := s.agents[index]
	enabled := false
	if changes.AdminStateUp != nil {
		enabled = agent.AdminDown && *changes.AdminStateUp
		agent.AdminDown = !*changes.AdminStateUp
	}
	if changes.SetDescription {
		agent.Description = changes.Description
	}
	s.agents[index] = agent
	if enabled && agent.Type == domain.AgentTypeDHCP {
		s.resyncDHCPLocked()
	}
	return s.reportedAgent(agent), nil
}

func (s *Service) DeleteAgent(id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, err := s.agentIndex(id)
	if err != nil {
		return err
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	s.agents = slices.Delete(s.agents, index, index+1)
	s.unbindDHCPAgentLocked(id)
	s.unbindL3AgentLocked(id)
	return nil
}
