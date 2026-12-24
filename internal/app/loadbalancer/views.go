package loadbalancer

import (
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// LoadBalancerView is a load balancer with its children.
type LoadBalancerView struct {
	domain.LoadBalancer
	Listeners []domain.Listener
	Pools     []PoolView
}

// PoolView is a pool with its children and the listeners that use it.
type PoolView struct {
	domain.Pool
	ListenerIDs []string
	Members     []domain.Member
	Monitor     *domain.HealthMonitor
}

func (s *Service) viewBalancer(balancer *domain.LoadBalancer) LoadBalancerView {
	view := LoadBalancerView{LoadBalancer: *balancer, Listeners: []domain.Listener{}, Pools: []PoolView{}}
	view.Tags = slices.Clone(balancer.Tags)
	view.AdditionalVIPs = slices.Clone(balancer.AdditionalVIPs)
	view.VIP.SecurityGroupIDs = slices.Clone(balancer.VIP.SecurityGroupIDs)
	for _, listener := range s.listenersOf(balancer.ID) {
		view.Listeners = append(view.Listeners, copyListener(listener))
	}
	for _, pool := range s.poolsOf(balancer.ID) {
		view.Pools = append(view.Pools, s.viewPool(pool))
	}
	return view
}

func copyListener(listener *domain.Listener) domain.Listener {
	copied := *listener
	copied.Tags = slices.Clone(listener.Tags)
	copied.InsertHeaders = maps.Clone(listener.InsertHeaders)
	return copied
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
