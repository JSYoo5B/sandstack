package loadbalancer

import (
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// LoadBalancerView is a load balancer with its children.
type LoadBalancerView struct {
	domain.LoadBalancer
	Listeners []ListenerView
	Pools     []PoolView
}

// ListenerView is a listener with its L7 policies and the pools it sends
// requests to.
type ListenerView struct {
	domain.Listener
	L7Policies []L7PolicyView
	PoolIDs    []string
}

type L7PolicyView struct {
	domain.L7Policy
	Rules []domain.L7Rule
}

// PoolView is a pool with its children and the listeners that use it.
type PoolView struct {
	domain.Pool
	ListenerIDs []string
	Members     []domain.Member
	Monitor     *domain.HealthMonitor
}

func (s *Service) viewBalancer(balancer *domain.LoadBalancer) LoadBalancerView {
	view := LoadBalancerView{LoadBalancer: *balancer, Listeners: []ListenerView{}, Pools: []PoolView{}}
	view.Tags = slices.Clone(balancer.Tags)
	view.AdditionalVIPs = slices.Clone(balancer.AdditionalVIPs)
	view.VIP.SecurityGroupIDs = slices.Clone(balancer.VIP.SecurityGroupIDs)
	for _, listener := range s.listenersOf(balancer.ID) {
		view.Listeners = append(view.Listeners, s.viewListener(listener))
	}
	for _, pool := range s.poolsOf(balancer.ID) {
		view.Pools = append(view.Pools, s.viewPool(pool))
	}
	return view
}

func (s *Service) viewListener(listener *domain.Listener) ListenerView {
	view := ListenerView{Listener: *listener, L7Policies: []L7PolicyView{}, PoolIDs: s.poolsUsedBy(listener)}
	view.Tags = slices.Clone(listener.Tags)
	view.InsertHeaders = maps.Clone(listener.InsertHeaders)
	for _, policy := range s.l7PoliciesOf(listener.ID) {
		view.L7Policies = append(view.L7Policies, s.viewL7Policy(policy))
	}
	return view
}

func (s *Service) viewL7Policy(policy *domain.L7Policy) L7PolicyView {
	return L7PolicyView{L7Policy: *policy, Rules: s.viewL7Rules(policy.ID)}
}

func (s *Service) viewL7Rules(policyID string) []domain.L7Rule {
	rules := []domain.L7Rule{}
	for _, rule := range s.l7RulesOf(policyID) {
		rules = append(rules, *rule)
	}
	return rules
}

func (s *Service) viewPool(pool *domain.Pool) PoolView {
	view := PoolView{Pool: *pool, ListenerIDs: []string{}, Members: []domain.Member{}}
	if pool.SessionPersistence != nil {
		persistence := *pool.SessionPersistence
		view.SessionPersistence = &persistence
	}
	for _, listener := range s.listenersUsing(pool.ID) {
		view.ListenerIDs = append(view.ListenerIDs, listener.ID)
	}
	for _, member := range s.membersOf(pool.ID) {
		view.Members = append(view.Members, *member)
	}
	if monitor := s.monitorOf(pool.ID); monitor != nil {
		copied := *monitor
		view.Monitor = &copied
	}
	return view
}
