package network

import (
	"errors"
	"net/netip"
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

// scheduleGatewaysLocked hosts a router on every gateway agent when an update
// builds its gateways again or changes its zone hints. The hosts outlive the
// gateway.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1692-L1803
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/commands.py#L1315-L1323
func (s *Service) scheduleGatewaysLocked(before, after domain.Router) {
	if len(routerGateways(after)) == 0 ||
		slices.Equal(before.AvailabilityZoneHints, after.AvailabilityZoneHints) &&
			!s.rebuildsGatewaysLocked(before, after) {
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

// rebuildsGatewaysLocked compares the updated gateways with the default routes
// and SNAT rules that the router had before, as ML2/OVN does. An address on a
// subnet without a default route therefore builds them again on every update,
// and a new address on the same subnet only when an SNAT rule uses another one.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1525-L1577
func (s *Service) rebuildsGatewaysLocked(before, after domain.Router) bool {
	gateways := routerGateways(after)
	if len(routerGateways(before)) != len(gateways) {
		return true
	}
	routed := s.defaultRouteSubnetsLocked(before)
	translated := s.snatAddressesLocked(before)
	for _, gateway := range gateways {
		for _, fixedIP := range gateway.FixedIPs() {
			if !slices.Contains(routed, fixedIP.SubnetID) {
				return true
			}
			if fixedIP.Address.Is4() && slices.ContainsFunc(translated, func(address netip.Addr) bool {
				return address != fixedIP.Address
			}) {
				return true
			}
		}
	}
	// A router without a default route monitors none.
	return after.DefaultRouteBFD != (before.DefaultRouteBFD && len(routed) > 0)
}

// defaultRouteSubnetsLocked lists the subnets whose gateway is a default route
// of the router. Extra gateways contribute theirs only with ECMP.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1476-L1523
func (s *Service) defaultRouteSubnetsLocked(router domain.Router) []string {
	var routed []string
	for i, gateway := range routerGateways(router) {
		if i > 0 && !router.DefaultRouteECMP {
			break
		}
		for _, fixedIP := range gateway.FixedIPs() {
			if s.subnets[fixedIP.SubnetID].Gateway.IsValid() {
				routed = append(routed, fixedIP.SubnetID)
			}
		}
	}
	return routed
}

// snatAddressesLocked lists the external addresses of the router's SNAT rules,
// which exist only while an interface has an IPv4 subnet.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L2337-L2359
func (s *Service) snatAddressesLocked(router domain.Router) []netip.Addr {
	if router.Gateway == nil || !router.Gateway.EnableSNAT || !s.hasIPv4InterfaceLocked(router.ID) {
		return nil
	}
	var addresses []netip.Addr
	for _, gateway := range routerGateways(router) {
		for _, fixedIP := range gateway.FixedIPs() {
			if fixedIP.Address.Is4() {
				addresses = append(addresses, fixedIP.Address)
			}
		}
	}
	return addresses
}

func (s *Service) hasIPv4InterfaceLocked(routerID string) bool {
	for _, port := range s.ports {
		if recordedRouterInterface(port, routerID) &&
			slices.ContainsFunc(port.FixedIPs(), func(fixedIP domain.FixedIP) bool { return fixedIP.Address.Is4() }) {
			return true
		}
	}
	return false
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
