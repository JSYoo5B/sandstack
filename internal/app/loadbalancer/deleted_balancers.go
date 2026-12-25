package loadbalancer

import (
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// deletedBalancerAge is Octavia's default load_balancer_expiry_age.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/config.py#L683-L685
const deletedBalancerAge = 604800 * time.Second

type deletedBalancer struct {
	view LoadBalancerView
	at   time.Time
}

// keepDeleted remembers a load balancer that is about to be removed. Octavia
// keeps its row in DELETED, unlike the rows of other resources.
//
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/tasks/database_tasks.py#L1212-L1230
func (s *Service) keepDeleted(balancer *domain.LoadBalancer) {
	now := s.now()
	for id, deleted := range s.deleted {
		if now.Sub(deleted.at) > deletedBalancerAge {
			delete(s.deleted, id)
		}
	}
	view := s.viewBalancer(balancer)
	view.ProvisioningStatus = "DELETED"
	s.deleted[balancer.ID] = deletedBalancer{view: view, at: now}
}
