// Package loadbalancer serves Octavia's load balancing resources from memory.
package loadbalancer

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

const (
	ProviderAmphora = "amphora"
	// ProviderOctavia is Octavia's deprecated alias of the amphora provider.
	ProviderOctavia = "octavia"
)

// Service owns every load balancing resource. Work that Octavia hands to its
// worker finishes before the next request unless it is held.
type Service struct {
	mu         sync.Mutex
	networking Networking
	policy     *Policy
	now        func() time.Time
	newID      func() string

	balancers  map[string]*domain.LoadBalancer
	listeners  map[string]*domain.Listener
	l7Policies map[string]*domain.L7Policy
	l7Rules    map[string]*domain.L7Rule
	pools      map[string]*domain.Pool
	members    map[string]*domain.Member
	monitors   map[string]*domain.HealthMonitor
	order      map[string]uint64
	sequence   uint64
	quotas     map[string]domain.Quota
	pending    map[string]operation
	held       bool
}

// operation is the work one load balancer waits for. Targets are the child
// resources a failure leaves in ERROR; none means the load balancer itself.
// A failover rebuilds everything, so it also clears the errors of children.
type operation struct {
	targets  []*domain.Resource
	failover bool
}

func New(networking Networking, policy *Policy, now func() time.Time, newID func() string) *Service {
	service := &Service{networking: networking, policy: policy, now: now, newID: newID}
	service.clear()
	return service
}

func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.clear()
}

func (s *Service) clear() {
	s.balancers = make(map[string]*domain.LoadBalancer)
	s.listeners = make(map[string]*domain.Listener)
	s.l7Policies = make(map[string]*domain.L7Policy)
	s.l7Rules = make(map[string]*domain.L7Rule)
	s.pools = make(map[string]*domain.Pool)
	s.members = make(map[string]*domain.Member)
	s.monitors = make(map[string]*domain.HealthMonitor)
	s.order = make(map[string]uint64)
	s.sequence = 0
	s.quotas = make(map[string]domain.Quota)
	s.pending = make(map[string]operation)
	s.held = false
}

// SetHoldOperations keeps later work pending until FinishOperation ends it.
func (s *Service) SetHoldOperations(held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.held = held
}

// FinishOperation completes or fails the work a load balancer waits for.
func (s *Service) FinishOperation(balancerID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, found := s.balancers[balancerID]; !found {
		return ErrLoadBalancerNotFound
	}
	if _, found := s.pending[balancerID]; !found {
		return ErrOperationNotPending
	}
	if failed {
		s.fail(balancerID)
	} else {
		s.complete(balancerID)
	}
	return nil
}

// start records the work a request handed to the worker. Callers take their
// response before calling settle, so it still reports the pending status.
func (s *Service) start(balancerID string, targets ...*domain.Resource) {
	s.pending[balancerID] = operation{targets: targets}
}

func (s *Service) settle(balancerID string) {
	if !s.held {
		s.complete(balancerID)
	}
}

func (s *Service) complete(balancerID string) {
	work := s.pending[balancerID]
	delete(s.pending, balancerID)
	balancer := s.balancers[balancerID]
	if balancer.ProvisioningStatus == domain.ProvisioningDelete {
		s.finishDeletion(balancer)
		return
	}
	if work.failover {
		s.rebuildChildren(balancerID)
	}
	now := s.now().UTC()
	for _, pool := range s.poolsOf(balancerID) {
		if pool.ProvisioningStatus == domain.ProvisioningDelete {
			s.removePool(pool.ID)
			continue
		}
		for _, member := range s.membersOf(pool.ID) {
			if member.ProvisioningStatus == domain.ProvisioningDelete {
				s.forget(member.ID)
				delete(s.members, member.ID)
				continue
			}
			activate(&member.Resource, now)
		}
		if monitor := s.monitorOf(pool.ID); monitor != nil {
			if monitor.ProvisioningStatus == domain.ProvisioningDelete {
				s.removeMonitor(monitor)
			} else {
				activate(&monitor.Resource, now)
			}
		}
		activate(&pool.Resource, now)
	}
	for _, listener := range s.listenersOf(balancerID) {
		if listener.ProvisioningStatus == domain.ProvisioningDelete {
			s.removeListener(listener)
			continue
		}
		s.completeL7Policies(listener.ID, now)
		activate(&listener.Resource, now)
	}
	activate(&balancer.Resource, now)
	s.refreshOperatingStatuses(balancer)
}

func (s *Service) completeL7Policies(listenerID string, now time.Time) {
	for _, policy := range s.l7PoliciesOf(listenerID) {
		if policy.ProvisioningStatus == domain.ProvisioningDelete {
			s.removeL7Policy(policy)
			continue
		}
		for _, rule := range s.l7RulesOf(policy.ID) {
			if rule.ProvisioningStatus == domain.ProvisioningDelete {
				s.removeL7Rule(rule)
				continue
			}
			activate(&rule.Resource, now)
		}
		activate(&policy.Resource, now)
	}
}

// rebuildChildren gives children in ERROR another chance to become ACTIVE.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/tasks/database_tasks.py#L1043-L1053
func (s *Service) rebuildChildren(balancerID string) {
	children := []*domain.Resource{}
	for _, listener := range s.listenersOf(balancerID) {
		children = append(children, &listener.Resource)
		for _, policy := range s.l7PoliciesOf(listener.ID) {
			children = append(children, &policy.Resource)
			for _, rule := range s.l7RulesOf(policy.ID) {
				children = append(children, &rule.Resource)
			}
		}
	}
	for _, pool := range s.poolsOf(balancerID) {
		children = append(children, &pool.Resource)
		for _, member := range s.membersOf(pool.ID) {
			children = append(children, &member.Resource)
		}
		if monitor := s.monitorOf(pool.ID); monitor != nil {
			children = append(children, &monitor.Resource)
		}
	}
	for _, child := range children {
		if child.ProvisioningStatus == domain.ProvisioningError {
			child.ProvisioningStatus = domain.ProvisioningUpdate
		}
	}
}

// fail leaves the resource being worked on in ERROR. A failed child frees the
// load balancer and its other children again.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/tasks/lifecycle_tasks.py
func (s *Service) fail(balancerID string) {
	work := s.pending[balancerID]
	delete(s.pending, balancerID)
	balancer := s.balancers[balancerID]
	now := s.now().UTC()
	if len(work.targets) == 0 {
		balancer.ProvisioningStatus, balancer.UpdatedAt = domain.ProvisioningError, now
		return
	}
	for _, target := range work.targets {
		target.ProvisioningStatus, target.UpdatedAt = domain.ProvisioningError, now
	}
	for _, listener := range s.listenersOf(balancerID) {
		for _, policy := range s.l7PoliciesOf(listener.ID) {
			activate(&policy.Resource, now)
		}
		activate(&listener.Resource, now)
	}
	for _, pool := range s.poolsOf(balancerID) {
		activate(&pool.Resource, now)
	}
	activate(&balancer.Resource, now)
}

// activate ends a pending change. Resources in ERROR keep their status until a
// change of their own succeeds.
func activate(resource *domain.Resource, now time.Time) {
	switch resource.ProvisioningStatus {
	case domain.ProvisioningCreate, domain.ProvisioningUpdate:
		resource.ProvisioningStatus, resource.UpdatedAt = domain.ProvisioningActive, now
	}
}

// refreshOperatingStatuses reports what the health manager would see from
// amphorae whose members all answer.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/amphorae/drivers/health/heartbeat_base.py#L388-L600
func (s *Service) refreshOperatingStatuses(balancer *domain.LoadBalancer) {
	online := func(up bool) domain.OperatingStatus {
		if up {
			return domain.OperatingOnline
		}
		return domain.OperatingOffline
	}
	balancer.OperatingStatus = online(balancer.Enabled)
	served := make(map[string]bool)
	for _, listener := range s.listenersOf(balancer.ID) {
		up := balancer.Enabled && listener.Enabled
		listener.OperatingStatus = online(up)
		if up {
			for _, poolID := range s.poolsUsedBy(listener) {
				served[poolID] = true
			}
		}
		for _, policy := range s.l7PoliciesOf(listener.ID) {
			for _, rule := range s.l7RulesOf(policy.ID) {
				if rule.ProvisioningStatus == domain.ProvisioningActive {
					rule.OperatingStatus = online(rule.Enabled)
				}
			}
			if policy.ProvisioningStatus == domain.ProvisioningActive {
				policy.OperatingStatus = online(policy.Enabled)
			}
		}
	}
	for _, pool := range s.poolsOf(balancer.ID) {
		up := pool.Enabled && served[pool.ID]
		pool.OperatingStatus = online(up)
		monitor := s.monitorOf(pool.ID)
		if monitor != nil {
			monitor.OperatingStatus = online(monitor.Enabled)
		}
		if !up {
			continue
		}
		for _, member := range s.membersOf(pool.ID) {
			switch {
			case !member.Enabled:
				member.OperatingStatus = domain.OperatingOffline
			case monitor == nil || !monitor.Enabled:
				member.OperatingStatus = domain.OperatingNoMonitor
			default:
				member.OperatingStatus = domain.OperatingOnline
			}
		}
	}
}

// finishDeletion removes a load balancer after its children and its VIP port.
// When Networking keeps the port, the load balancer stays in ERROR and can be
// deleted again. Its children are gone by then.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/load_balancer_flows.py#L335-L370
func (s *Service) finishDeletion(balancer *domain.LoadBalancer) {
	s.removeChildren(balancer.ID)
	if err := s.deallocateVIP(balancer); err != nil {
		balancer.ProvisioningStatus, balancer.UpdatedAt = domain.ProvisioningError, s.now().UTC()
		return
	}
	s.forget(balancer.ID)
	delete(s.balancers, balancer.ID)
}

// deallocateVIP keeps a port that something else has taken over, such as a trunk
// with the port as its subport.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/network/drivers/neutron/allowed_address_pairs.py#L496-L509
func (s *Service) deallocateVIP(balancer *domain.LoadBalancer) error {
	if !balancer.VIP.OwnsPort {
		return nil
	}
	port, found := s.networking.Port(Viewer{Admin: true}, balancer.VIP.PortID)
	if !found || port.DeviceOwner != vipDeviceOwner {
		return nil
	}
	return s.networking.DeletePort(balancer.ProjectID, balancer.VIP.PortID)
}

// discard undoes a refused create. No client has seen the new VIP port, so
// nothing can hold on to it.
func (s *Service) discard(balancer *domain.LoadBalancer) {
	s.removeChildren(balancer.ID)
	_ = s.deallocateVIP(balancer)
	s.forget(balancer.ID)
	delete(s.balancers, balancer.ID)
}

func (s *Service) removeChildren(balancerID string) {
	for _, listener := range s.listenersOf(balancerID) {
		s.removeListener(listener)
	}
	for _, pool := range s.poolsOf(balancerID) {
		s.removePool(pool.ID)
	}
}

func (s *Service) removeListener(listener *domain.Listener) {
	for _, policy := range s.l7PoliciesOf(listener.ID) {
		s.removeL7Policy(policy)
	}
	s.forget(listener.ID)
	delete(s.listeners, listener.ID)
}

func (s *Service) removePool(poolID string) {
	for _, member := range s.membersOf(poolID) {
		s.forget(member.ID)
		delete(s.members, member.ID)
	}
	if monitor := s.monitorOf(poolID); monitor != nil {
		s.forget(monitor.ID)
		delete(s.monitors, monitor.ID)
	}
	for _, listener := range s.listeners {
		if listener.DefaultPoolID == poolID {
			listener.DefaultPoolID = ""
		}
	}
	s.forget(poolID)
	delete(s.pools, poolID)
}

func (s *Service) removeMonitor(monitor *domain.HealthMonitor) {
	for _, member := range s.membersOf(monitor.PoolID) {
		member.OperatingStatus = domain.OperatingNoMonitor
	}
	s.forget(monitor.ID)
	delete(s.monitors, monitor.ID)
}

func (s *Service) forget(id string) { delete(s.order, id) }

func (s *Service) newResource(projectID string, settings Settings) domain.Resource {
	id := s.newID()
	s.sequence++
	s.order[id] = s.sequence
	return domain.Resource{
		ID: id, ProjectID: projectID,
		Name: settings.Name, Description: settings.Description,
		Enabled: settings.Enabled, Tags: slices.Clone(settings.Tags),
		ProvisioningStatus: domain.ProvisioningCreate,
		OperatingStatus:    domain.OperatingOffline,
		CreatedAt:          s.now().UTC(),
	}
}

// Settings are the fields every resource takes when it is created.
type Settings struct {
	Name        string
	Description string
	Enabled     bool
	Tags        []string
}

// SettingsUpdate changes those fields; nil leaves a field alone.
type SettingsUpdate struct {
	Name        *string
	Description *string
	Enabled     *bool
	Tags        *[]string
}

func (u SettingsUpdate) apply(resource *domain.Resource) {
	set(&resource.Name, u.Name)
	set(&resource.Description, u.Description)
	set(&resource.Enabled, u.Enabled)
	set(&resource.Tags, u.Tags)
}

func set[T any](field *T, value *T) {
	if value != nil {
		*field = *value
	}
}

func inOrder[T any](s *Service, items map[string]*T, keep func(*T) bool) []*T {
	kept := []*T{}
	ids := slices.SortedFunc(maps.Keys(items), func(a, b string) int { return cmp.Compare(s.order[a], s.order[b]) })
	for _, id := range ids {
		if keep(items[id]) {
			kept = append(kept, items[id])
		}
	}
	return kept
}

func (s *Service) listenersOf(balancerID string) []*domain.Listener {
	return inOrder(s, s.listeners, func(l *domain.Listener) bool { return l.LoadBalancerID == balancerID })
}

func (s *Service) poolsOf(balancerID string) []*domain.Pool {
	return inOrder(s, s.pools, func(p *domain.Pool) bool { return p.LoadBalancerID == balancerID })
}

func (s *Service) membersOf(poolID string) []*domain.Member {
	return inOrder(s, s.members, func(m *domain.Member) bool { return m.PoolID == poolID })
}

// listenersUsing returns the listeners with the pool as their default, then
// those that redirect requests to it.
func (s *Service) listenersUsing(poolID string) []*domain.Listener {
	using := inOrder(s, s.listeners, func(l *domain.Listener) bool { return l.DefaultPoolID == poolID })
	return append(using, inOrder(s, s.listeners, func(l *domain.Listener) bool {
		return l.DefaultPoolID != poolID && slices.Contains(s.poolsUsedBy(l), poolID)
	})...)
}

func (s *Service) monitorOf(poolID string) *domain.HealthMonitor {
	for _, monitor := range s.monitors {
		if monitor.PoolID == poolID {
			return monitor
		}
	}
	return nil
}

// lockBalancer moves a load balancer and the listeners a child change touches
// to PENDING_UPDATE, or refuses when other work is still running.
func (s *Service) lockBalancer(balancerID string, listeners ...*domain.Listener) error {
	balancer := s.balancers[balancerID]
	if !balancer.ProvisioningStatus.Mutable() {
		return immutable(balancerResource, balancerID)
	}
	balancer.ProvisioningStatus = domain.ProvisioningUpdate
	for _, listener := range listeners {
		listener.ProvisioningStatus = domain.ProvisioningUpdate
	}
	return nil
}

func (s *Service) mutableBalancer(balancerID string) error {
	if !s.balancers[balancerID].ProvisioningStatus.Mutable() {
		return immutable(balancerResource, balancerID)
	}
	return nil
}
