package loadbalancer

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// SetMemberFailing decides whether a member answers its health monitor, and
// updates the statuses that depend on it.
func (s *Service) SetMemberFailing(id string, failing bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	member, found := s.members[id]
	if !found {
		return ErrMemberNotFound
	}
	pool := s.pools[member.PoolID]
	balancer := s.balancers[pool.LoadBalancerID]
	if balancer.ProvisioningStatus != domain.ProvisioningActive {
		return ErrLoadBalancerBusy
	}
	if !member.Enabled || !s.monitored(pool) || pool.OperatingStatus == domain.OperatingOffline {
		return ErrMemberNotMonitored
	}
	member.Failing = failing
	s.refreshOperatingStatuses(balancer)
	return nil
}

// SetListenerStatistics replaces the counters of a listener.
func (s *Service) SetListenerStatistics(id string, statistics domain.Statistics) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	listener, found := s.listeners[id]
	if !found {
		return ErrListenerNotFound
	}
	listener.Statistics = statistics
	return nil
}

func (s *Service) monitored(pool *domain.Pool) bool {
	monitor := s.monitorOf(pool.ID)
	return monitor != nil && monitor.Enabled
}

func operating(up bool) domain.OperatingStatus {
	if up {
		return domain.OperatingOnline
	}
	return domain.OperatingOffline
}

// refreshOperatingStatuses reports what the health manager would see from
// amphorae that all answer. A pool that is down makes the load balancer ERROR,
// and a failing member of a pool that is up makes both DEGRADED. A listener
// does not follow its pools.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/amphorae/drivers/health/heartbeat_base.py#L388-L600
func (s *Service) refreshOperatingStatuses(balancer *domain.LoadBalancer) {
	served := make(map[string]bool)
	for _, listener := range s.listenersOf(balancer.ID) {
		up := balancer.Enabled && listener.Enabled
		listener.OperatingStatus = operating(up)
		if up {
			for _, poolID := range s.poolsUsedBy(listener) {
				served[poolID] = true
			}
		}
		s.refreshL7Statuses(listener.ID)
	}
	poolStatuses := []domain.OperatingStatus{}
	for _, pool := range s.poolsOf(balancer.ID) {
		if monitor := s.monitorOf(pool.ID); monitor != nil {
			monitor.OperatingStatus = operating(monitor.Enabled)
		}
		pool.OperatingStatus = domain.OperatingOffline
		if pool.Enabled && served[pool.ID] {
			s.refreshPool(pool)
			poolStatuses = append(poolStatuses, pool.OperatingStatus)
		}
	}
	balancer.OperatingStatus = operating(balancer.Enabled)
	for _, status := range []domain.OperatingStatus{domain.OperatingDegraded, domain.OperatingError} {
		if slices.Contains(poolStatuses, status) {
			balancer.OperatingStatus = status
		}
	}
}

func (s *Service) refreshL7Statuses(listenerID string) {
	for _, policy := range s.l7PoliciesOf(listenerID) {
		for _, rule := range s.l7RulesOf(policy.ID) {
			if rule.ProvisioningStatus == domain.ProvisioningActive {
				rule.OperatingStatus = operating(rule.Enabled)
			}
		}
		if policy.ProvisioningStatus == domain.ProvisioningActive {
			policy.OperatingStatus = operating(policy.Enabled)
		}
	}
}

func (s *Service) refreshPool(pool *domain.Pool) {
	members, monitored := s.membersOf(pool.ID), s.monitored(pool)
	pool.OperatingStatus = domain.OperatingOnline
	for _, member := range members {
		member.OperatingStatus = memberStatus(pool, member, monitored)
		if member.OperatingStatus == domain.OperatingError {
			pool.OperatingStatus = domain.OperatingDegraded
		}
	}
	if poolDown(pool, members, monitored) {
		pool.OperatingStatus = domain.OperatingError
	}
}

// memberStatus follows what HAProxy and, for datagram protocols, LVS report.
// HAProxy only calls a server without weight draining once a check found it up.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/amphorae/backends/utils/haproxy_query.py
func memberStatus(pool *domain.Pool, member *domain.Member, monitored bool) domain.OperatingStatus {
	switch {
	case !member.Enabled:
		return domain.OperatingOffline
	case monitored && member.Failing:
		return domain.OperatingError
	case member.Weight == 0 && (monitored || domain.Datagram(pool.Protocol)):
		return domain.OperatingDraining
	case !monitored:
		return domain.OperatingNoMonitor
	default:
		return domain.OperatingOnline
	}
}

// poolDown reports whether a pool has members and none of them works. To
// HAProxy a server without weight does not work, while LVS keeps it.
// https://github.com/haproxy/haproxy/blob/v2.8.0/src/stats.c
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/amphorae/backends/utils/keepalivedlvs_query.py
func poolDown(pool *domain.Pool, members []*domain.Member, monitored bool) bool {
	enabled, working := 0, 0
	for _, member := range members {
		if !member.Enabled {
			continue
		}
		enabled++
		if (!monitored || !member.Failing) && (member.Weight > 0 || domain.Datagram(pool.Protocol)) {
			working++
		}
	}
	if domain.Datagram(pool.Protocol) {
		return enabled > 0 && working == 0
	}
	return len(members) > 0 && working == 0
}
