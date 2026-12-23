package network

import (
	"errors"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrInvalidL3Agent = errors.New("not a usable L3 agent")

// scheduleRouterLocked binds an unhosted router to an enabled L3 agent.
// Neutron does this when it notifies agents of a router change. Its default
// scheduler ignores availability zone hints.
func (s *Service) scheduleRouterLocked(routerID string) {
	if _, exists := s.routers[routerID]; !exists {
		return
	}
	if _, hosted := s.l3Bindings[routerID]; hosted {
		return
	}
	for _, agent := range s.agents {
		if agent.Type == domain.AgentTypeL3 && !agent.AdminDown {
			s.l3Bindings[routerID] = agent.ID
			return
		}
	}
}

// resyncL3Locked models the agent's full synchronization, which binds every
// unhosted router.
func (s *Service) resyncL3Locked() {
	for routerID := range s.routers {
		s.scheduleRouterLocked(routerID)
	}
}

func (s *Service) ListL3AgentRouters(agentID string) ([]domain.Router, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	routers := []domain.Router{}
	hosted := false
	for routerID, hostID := range s.l3Bindings {
		if hostID != agentID {
			continue
		}
		hosted = true
		if router, ok := s.routers[routerID]; ok {
			routers = append(routers, cloneRouter(router))
		}
	}
	if !hosted {
		if _, err := s.agentIndex(agentID); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(routers, func(a, b domain.Router) int { return strings.Compare(a.ID, b.ID) })
	return routers, nil
}

// AddRouterToL3Agent leaves a router that the agent already hosts unchanged.
func (s *Service) AddRouterToL3Agent(agentID, routerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.routers[routerID]; !ok {
		return ErrRouterNotFound
	}
	index, err := s.agentIndex(agentID)
	if err != nil {
		return err
	}
	if agent := s.agents[index]; agent.Type != domain.AgentTypeL3 || agent.AdminDown {
		return ErrInvalidL3Agent
	}
	s.l3Bindings[routerID] = agentID
	return nil
}

// RemoveRouterFromL3Agent succeeds for a router the agent does not host, as
// Neutron deletes the binding without checking it and then reads the router.
func (s *Service) RemoveRouterFromL3Agent(agentID, routerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.agentIndex(agentID); err != nil {
		return err
	}
	if s.l3Bindings[routerID] == agentID {
		delete(s.l3Bindings, routerID)
	}
	if _, ok := s.routers[routerID]; !ok {
		return ErrRouterNotFound
	}
	return nil
}

// ListRouterL3Agents answers an unknown router with no agents, as Neutron only
// reads the bindings.
func (s *Service) ListRouterL3Agents(routerID string) []domain.Agent {
	s.mu.RLock()
	defer s.mu.RUnlock()

	agents := []domain.Agent{}
	if _, ok := s.routers[routerID]; !ok {
		return agents
	}
	if index, err := s.agentIndex(s.l3Bindings[routerID]); err == nil {
		agents = append(agents, s.reportedAgent(s.agents[index]))
	}
	return agents
}

func (s *Service) unbindL3AgentLocked(agentID string) {
	maps.DeleteFunc(s.l3Bindings, func(_, hostID string) bool { return hostID == agentID })
}
