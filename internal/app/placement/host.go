package placement

import (
	"reflect"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

// hostReport is the last report of a host, which tells what changed since.
type hostReport struct {
	host   domain.Host
	claims []domain.Claim
}

// ReportHost brings a host's provider and the allocations on it up to date
// with the service that runs the host. It writes only what changed since the
// last report, so what users change in between stays.
func (s *Service) ReportHost(host domain.Host, claims []domain.Claim) {
	s.mu.Lock()
	defer s.mu.Unlock()

	previous := s.hosts[host.UUID]
	record, exists := s.find(host.UUID)
	if !exists {
		if s.nameTaken(host.Name, nil) {
			return
		}
		now := s.now().UTC()
		record = &provider{ResourceProvider: domain.ResourceProvider{
			UUID: host.UUID, Name: host.Name, CreatedAt: now, UpdatedAt: now,
		}}
		s.providers = append(s.providers, record)
		for _, inventory := range host.Inventories {
			record.store(inventory, now)
		}
		s.bump(record)
		previous = hostReport{}
	}
	if !slices.Equal(previous.host.Traits, host.Traits) {
		record.traits = merge(record.traits, previous.host.Traits, host.Traits)
		s.bump(record)
	}
	if !slices.Equal(previous.host.Aggregates, host.Aggregates) {
		record.aggregates = merge(record.aggregates, previous.host.Aggregates, host.Aggregates)
		s.bump(record)
	}
	// Every request reports, so the claims are matched by consumer.
	known := make(map[string]domain.Claim, len(previous.claims))
	for _, claim := range previous.claims {
		known[claim.ConsumerUUID] = claim
	}
	var changed []domain.Claim
	for _, claim := range claims {
		if before, ok := known[claim.ConsumerUUID]; !ok || !reflect.DeepEqual(before, claim) {
			changed = append(changed, claim)
		}
		delete(known, claim.ConsumerUUID)
	}
	for _, claim := range previous.claims {
		if _, gone := known[claim.ConsumerUUID]; gone {
			s.release(record, claim.ConsumerUUID)
		}
	}
	for _, claim := range changed {
		s.claim(record, claim)
	}
	if s.hosts == nil {
		s.hosts = map[string]hostReport{}
	}
	s.hosts[host.UUID] = hostReport{host: host, claims: claims}
}

// RemoveHost drops what the host's last report claimed, then every provider in
// its tree that no other consumer uses.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/client/report.py#L2402-L2448
func (s *Service) RemoveHost(uuid string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	report, reported := s.hosts[uuid]
	record, exists := s.find(uuid)
	if !reported || !exists {
		return
	}
	for _, claim := range report.claims {
		s.release(record, claim.ConsumerUUID)
	}
	delete(s.hosts, uuid)
	s.removeTree(record)
}

func (s *Service) removeTree(top *provider) {
	for _, candidate := range slices.Clone(s.providers) {
		if candidate.parent == top {
			s.removeTree(candidate)
		}
	}
	// A provider in use stays, as it does when Nova deletes a host.
	_ = s.remove(top)
}

// merge replaces the names of the previous report with those of the current
// one and keeps the rest.
func merge(held, previous, current []string) []string {
	kept := slices.DeleteFunc(slices.Clone(held), func(name string) bool { return slices.Contains(previous, name) })
	return slices.Compact(slices.Sorted(slices.Values(append(kept, current...))))
}

func (s *Service) release(record *provider, consumerUUID string) {
	owner, ok := s.findConsumer(consumerUUID)
	if !ok {
		return
	}
	s.dropConsumer(owner)
	s.bump(record)
}

// claim writes what a consumer holds. Placement cannot store an allocation of a
// class that the provider has no inventory of, so the claim leaves it out.
// Capacity does not matter.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation.py#L216-L227
func (s *Service) claim(record *provider, claim domain.Claim) {
	now := s.now().UTC()
	var held []allocation
	for _, resource := range claim.Resources {
		if _, offered := record.inventory(resource.Class); offered {
			held = append(held, allocation{
				provider: record, class: resource.Class, used: resource.Amount, createdAt: now,
			})
		}
	}
	if len(held) == 0 {
		s.release(record, claim.ConsumerUUID)
		return
	}
	owner, ok := s.findConsumer(claim.ConsumerUUID)
	if !ok {
		owner = &consumer{Consumer: domain.Consumer{UUID: claim.ConsumerUUID}}
		s.consumers = append(s.consumers, owner)
	}
	owner.ProjectID, owner.UserID = claim.ProjectID, claim.UserID
	owner.Type = claim.Type
	owner.Generation++
	owner.allocations = held
	s.bump(record)
}
