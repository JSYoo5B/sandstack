package network

import (
	"errors"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	LowestHAChassisPriority  = 0
	HighestHAChassisPriority = 32767
)

var (
	ErrInvalidL3Agent           = errors.New("not a usable L3 agent")
	ErrRouterHosted             = errors.New("router is already hosted by the agent")
	ErrRouterNotHostedByAgent   = errors.New("router is not hosted by the agent")
	ErrInvalidHAChassisPriority = errors.New("chassis priority is out of range")
	ErrHAChassisPriorityTaken   = errors.New("chassis priority is already assigned")
	// ErrRouterChassisGroupMissing reports a router that never had a gateway,
	// which Neutron answers with a server error.
	ErrRouterChassisGroupMissing = errors.New("router has no chassis group")
)

// RouterHost is a gateway agent that hosts a router and its priority there.
type RouterHost struct {
	domain.Agent
	Priority int
}

func routerGateways(router domain.Router) []domain.RouterGateway {
	if router.Gateway == nil {
		return router.ExtraGateways
	}
	return append([]domain.RouterGateway{*router.Gateway}, router.ExtraGateways...)
}

// scheduleGatewaysLocked hosts a router on every gateway agent once its
// gateways or, for a router with a gateway, its zone hints or default route BFD
// change. The hosts outlive the gateway.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1692-L1803
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/commands.py#L1315-L1323
func (s *Service) scheduleGatewaysLocked(before, after domain.Router) {
	gateways := routerGateways(after)
	unchanged := slices.EqualFunc(routerGateways(before), gateways, func(a, b domain.RouterGateway) bool {
		return a.NetworkID == b.NetworkID && slices.Equal(a.FixedIPs(), b.FixedIPs())
	}) && slices.Equal(before.AvailabilityZoneHints, after.AvailabilityZoneHints) &&
		!changesGatewayBFD(before, after)
	if len(gateways) == 0 || unchanged {
		return
	}
	hosts := map[string]int{}
	for _, agent := range s.agents {
		if agent.Type == domain.AgentTypeOVNGateway {
			hosts[agent.ID] = HighestHAChassisPriority - len(hosts)
		}
	}
	if len(hosts) > 0 {
		s.l3Bindings[after.ID] = hosts
	}
}

// changesGatewayBFD reports whether a BFD change builds the gateways again. A
// gateway without an address has no default route to stop monitoring.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1525-L1577
func changesGatewayBFD(before, after domain.Router) bool {
	return before.DefaultRouteBFD != after.DefaultRouteBFD &&
		(after.DefaultRouteBFD || slices.ContainsFunc(routerGateways(after), func(gateway domain.RouterGateway) bool {
			return len(gateway.FixedIPs()) > 0
		}))
}

// ListL3AgentRouters lists the routers whose gateway the agent hosts.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L573-L591
func (s *Service) ListL3AgentRouters(agentID string) ([]domain.Router, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, err := s.agentIndex(agentID); err != nil {
		return nil, ErrInvalidL3Agent
	}
	routers := []domain.Router{}
	for routerID, hosts := range s.l3Bindings {
		router, exists := s.routers[routerID]
		if _, hosted := hosts[agentID]; hosted && exists && len(routerGateways(router)) > 0 {
			routers = append(routers, cloneRouter(router))
		}
	}
	slices.SortFunc(routers, func(a, b domain.Router) int { return strings.Compare(a.ID, b.ID) })
	return routers, nil
}

func priorityTaken(hosts map[string]int, priority int) bool {
	for _, taken := range hosts {
		if taken == priority {
			return true
		}
	}
	return false
}

func checkHAChassisPriority(priority int) error {
	if priority < LowestHAChassisPriority || priority > HighestHAChassisPriority {
		return ErrInvalidHAChassisPriority
	}
	return nil
}

// AddRouterToL3Agent places the agent below the current hosts unless the
// request names a priority. It does not consult the agent's administrative
// state.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L593-L652
func (s *Service) AddRouterToL3Agent(agentID, routerID string, priority *int) error {
	if priority != nil {
		if err := checkHAChassisPriority(*priority); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	router, ok := s.routers[routerID]
	if !ok {
		return ErrRouterNotFound
	}
	index, err := s.agentIndex(agentID)
	if err != nil {
		return ErrInvalidL3Agent
	}
	hosts, grouped := s.l3Bindings[routerID]
	if _, hosted := hosts[agentID]; hosted {
		return ErrRouterHosted
	}
	if priority != nil && priorityTaken(hosts, *priority) {
		return ErrHAChassisPriorityTaken
	}
	if s.agents[index].Type != domain.AgentTypeOVNGateway && len(routerGateways(router)) > 0 {
		return ErrInvalidL3Agent
	}
	assigned := HighestHAChassisPriority
	if priority != nil {
		assigned = *priority
	} else {
		for _, taken := range hosts {
			assigned = min(assigned, taken-1)
		}
		if err := checkHAChassisPriority(assigned); err != nil {
			return err
		}
	}
	if !grouped {
		return ErrRouterChassisGroupMissing
	}
	hosts[agentID] = assigned
	return nil
}

// hostsOnAgentLocked returns the hosts of a router that the agent hosts. An
// unknown router has none.
func (s *Service) hostsOnAgentLocked(agentID, routerID string) (map[string]int, error) {
	if _, err := s.agentIndex(agentID); err != nil {
		return nil, ErrInvalidL3Agent
	}
	hosts := s.l3Bindings[routerID]
	if _, hosted := hosts[agentID]; !hosted {
		return nil, ErrRouterNotHostedByAgent
	}
	return hosts, nil
}

// SetRouterPriority changes the priority of a router on its host. The current
// priority counts as assigned.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L654-L681
func (s *Service) SetRouterPriority(agentID, routerID string, priority int) error {
	if err := checkHAChassisPriority(priority); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	hosts, err := s.hostsOnAgentLocked(agentID, routerID)
	if err != nil {
		return err
	}
	if priorityTaken(hosts, priority) {
		return ErrHAChassisPriorityTaken
	}
	hosts[agentID] = priority
	return nil
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L683-L694
func (s *Service) RemoveRouterFromL3Agent(agentID, routerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	hosts, err := s.hostsOnAgentLocked(agentID, routerID)
	if err != nil {
		return err
	}
	delete(hosts, agentID)
	return nil
}

// ListRouterL3Agents answers an unknown router with no agents.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L552-L571
func (s *Service) ListRouterL3Agents(routerID string) []RouterHost {
	s.mu.RLock()
	defer s.mu.RUnlock()

	found := []RouterHost{}
	hosts := s.l3Bindings[routerID]
	for _, agent := range s.agents {
		if priority, hosted := hosts[agent.ID]; hosted && agent.Type == domain.AgentTypeOVNGateway {
			found = append(found, RouterHost{Agent: s.reportedAgent(agent), Priority: priority})
		}
	}
	return found
}

func (s *Service) unbindL3AgentLocked(agentID string) {
	for _, hosts := range s.l3Bindings {
		delete(hosts, agentID)
	}
}
