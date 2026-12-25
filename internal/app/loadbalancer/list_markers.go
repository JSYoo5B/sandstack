package loadbalancer

import domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"

// The Marked functions find the resource that a list marker names. Octavia looks
// it up among all rows of the kind, so a marker may name a resource of another
// project or of another parent, and a load balancer that was deleted. Only its
// place in the order is used, and the list never shows it.
//
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/common/pagination.py#L117-L118
func (s *Service) MarkedLoadBalancer(id string) (LoadBalancerView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if balancer, found := s.balancers[id]; found {
		return s.viewBalancer(balancer), true
	}
	deleted, found := s.deleted[id]
	return deleted.view, found && s.now().Sub(deleted.at) <= deletedBalancerAge
}

func (s *Service) MarkedListener(id string) (ListenerView, bool) {
	return marked(s, s.listeners, id, s.viewListener)
}

func (s *Service) MarkedPool(id string) (PoolView, bool) {
	return marked(s, s.pools, id, s.viewPool)
}

func (s *Service) MarkedMember(id string) (domain.Member, bool) {
	return marked(s, s.members, id, clone[domain.Member])
}

func (s *Service) MarkedMonitor(id string) (domain.HealthMonitor, bool) {
	return marked(s, s.monitors, id, clone[domain.HealthMonitor])
}

func (s *Service) MarkedL7Policy(id string) (L7PolicyView, bool) {
	return marked(s, s.l7Policies, id, s.viewL7Policy)
}

func (s *Service) MarkedL7Rule(id string) (domain.L7Rule, bool) {
	return marked(s, s.l7Rules, id, clone[domain.L7Rule])
}

func marked[R, V any](s *Service, rows map[string]*R, id string, view func(*R) V) (V, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, found := rows[id]
	if !found {
		var none V
		return none, false
	}
	return view(row), true
}

func clone[R any](row *R) R { return *row }
