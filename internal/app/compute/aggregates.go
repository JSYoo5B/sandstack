package compute

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync/atomic"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	ErrAggregateNotFound     = errors.New("aggregate not found")
	ErrAggregateNameExists   = errors.New("aggregate name exists")
	ErrAggregateHostExists   = errors.New("aggregate already has the host")
	ErrAggregateHostNotFound = errors.New("aggregate does not have the host")
)

// AggregateRefusal is a change that an aggregate does not accept. Zones lists
// the conflicting zones when Reason is empty.
type AggregateRefusal struct {
	ID     int
	Reason string
	Zones  []string
}

func (r *AggregateRefusal) Error() string {
	return "aggregate change refused"
}

type aggregateStore struct {
	records  []*domain.Aggregate
	lastID   int
	hostZone atomic.Pointer[string]
}

type AggregateUpdate struct {
	Name    *string
	SetZone bool
	Zone    string
}

type Aggregates struct {
	compute *Service
	newID   func() string
}

func NewAggregates(compute *Service, newID func() string) *Aggregates {
	return &Aggregates{compute: compute, newID: newID}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/aggregate.py#L184-L207
func (a *Aggregates) Create(name, zone string) (domain.Aggregate, error) {
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()

	store := &a.compute.aggregates
	if store.nameTaken(name, 0) {
		return domain.Aggregate{}, ErrAggregateNameExists
	}
	store.lastID++
	aggregate := &domain.Aggregate{
		ID: store.lastID, UUID: a.newID(), Name: name,
		Metadata: map[string]string{}, Hosts: []string{}, CreatedAt: a.compute.now().UTC(),
	}
	if zone != "" {
		aggregate.Metadata[domain.AggregateZoneKey] = zone
	}
	store.records = append(store.records, aggregate)
	return cloneAggregate(aggregate), nil
}

func (a *Aggregates) List() []domain.Aggregate {
	a.compute.mu.RLock()
	defer a.compute.mu.RUnlock()

	aggregates := make([]domain.Aggregate, len(a.compute.aggregates.records))
	for i, aggregate := range a.compute.aggregates.records {
		aggregates[i] = cloneAggregate(aggregate)
	}
	return aggregates
}

func (a *Aggregates) Get(id int) (domain.Aggregate, error) {
	a.compute.mu.RLock()
	defer a.compute.mu.RUnlock()

	aggregate, ok := a.compute.aggregates.find(id)
	if !ok {
		return domain.Aggregate{}, ErrAggregateNotFound
	}
	return cloneAggregate(aggregate), nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6836-L6855
func (a *Aggregates) Update(id int, update AggregateUpdate) (domain.Aggregate, error) {
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()

	aggregate, ok := a.compute.aggregates.find(id)
	if !ok {
		return domain.Aggregate{}, ErrAggregateNotFound
	}
	now := a.compute.now().UTC()
	if update.Name != nil && *update.Name != aggregate.Name {
		if a.compute.aggregates.nameTaken(*update.Name, id) {
			return domain.Aggregate{}, ErrAggregateNameExists
		}
		aggregate.Name = *update.Name
		aggregate.UpdatedAt = &now
	}
	if !update.SetZone {
		return cloneAggregate(aggregate), nil
	}
	if err := a.checkZone(aggregate, update.Zone, aggregate.Hosts, true); err != nil {
		return cloneAggregate(aggregate), err
	}
	aggregate.Metadata[domain.AggregateZoneKey] = update.Zone
	a.compute.aggregates.refreshHostZone()
	updated := cloneAggregate(aggregate)
	updated.UpdatedAt = &now
	return updated, nil
}

// SetMetadata merges the items into the metadata. A nil value removes its key.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6857-L6871
func (a *Aggregates) SetMetadata(id int, items map[string]*string) (domain.Aggregate, error) {
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()

	aggregate, ok := a.compute.aggregates.find(id)
	if !ok {
		return domain.Aggregate{}, ErrAggregateNotFound
	}
	if value, present := items[domain.AggregateZoneKey]; present {
		zone := ""
		if value != nil {
			zone = *value
		}
		if err := a.checkZone(aggregate, zone, aggregate.Hosts, true); err != nil {
			return domain.Aggregate{}, err
		}
	}
	for key, value := range items {
		if value == nil {
			delete(aggregate.Metadata, key)
		} else {
			aggregate.Metadata[key] = *value
		}
	}
	a.compute.aggregates.refreshHostZone()
	now := a.compute.now().UTC()
	updated := cloneAggregate(aggregate)
	updated.UpdatedAt = &now
	return updated, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L7019-L7071
func (a *Aggregates) AddHost(id int, host string) (domain.Aggregate, error) {
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()

	if host != ComputeHost || a.compute.computeHost.gone() {
		return domain.Aggregate{}, ErrComputeHostNotFound
	}
	aggregate, ok := a.compute.aggregates.find(id)
	if !ok {
		return domain.Aggregate{}, ErrAggregateNotFound
	}
	if zone, present := aggregate.Metadata[domain.AggregateZoneKey]; present {
		if err := a.checkZone(aggregate, zone, []string{host}, false); err != nil {
			return domain.Aggregate{}, err
		}
		if err := a.checkServersKeepZone(aggregate.ID, a.compute.aggregates.zoneOfHost(0), &zone, "added to"); err != nil {
			return domain.Aggregate{}, err
		}
	}
	if slices.Contains(aggregate.Hosts, host) {
		return cloneAggregate(aggregate), ErrAggregateHostExists
	}
	aggregate.Hosts = append(aggregate.Hosts, host)
	a.compute.aggregates.refreshHostZone()
	return cloneAggregate(aggregate), nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L7073-L7146
func (a *Aggregates) RemoveHost(id int, host string) (domain.Aggregate, error) {
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()

	if host != ComputeHost || a.compute.computeHost.gone() {
		return domain.Aggregate{}, ErrComputeHostNotFound
	}
	aggregate, ok := a.compute.aggregates.find(id)
	if !ok {
		return domain.Aggregate{}, ErrAggregateNotFound
	}
	if zone := aggregate.Metadata[domain.AggregateZoneKey]; zone != "" {
		remaining := a.compute.aggregates.zoneOfHost(id)
		if err := a.checkServersKeepZone(aggregate.ID, &zone, remaining, "removed from"); err != nil {
			return domain.Aggregate{}, err
		}
	}
	if !slices.Contains(aggregate.Hosts, host) {
		return domain.Aggregate{}, ErrAggregateHostNotFound
	}
	aggregate.Hosts = slices.DeleteFunc(aggregate.Hosts, func(member string) bool { return member == host })
	a.compute.aggregates.refreshHostZone()
	return cloneAggregate(aggregate), nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6899-L6947
func (a *Aggregates) checkZone(
	aggregate *domain.Aggregate, zone string, hosts []string, keepServers bool,
) error {
	if zone == "" {
		return &AggregateRefusal{ID: aggregate.ID,
			Reason: "Aggregate " + aggregate.Name + " does not support empty named availability zone"}
	}
	var conflicts []string
	for _, other := range a.compute.aggregates.records {
		otherZone, present := other.Metadata[domain.AggregateZoneKey]
		shared := slices.ContainsFunc(other.Hosts, func(host string) bool { return slices.Contains(hosts, host) })
		if present && shared && other.ID != aggregate.ID && otherZone != zone {
			conflicts = append(conflicts, otherZone)
		}
	}
	if conflicts != nil {
		return &AggregateRefusal{ID: aggregate.ID, Zones: conflicts}
	}
	current, present := aggregate.Metadata[domain.AggregateZoneKey]
	if keepServers && (!present || current != zone) && len(hosts) > 0 && a.compute.placedServers() > 0 {
		return &AggregateRefusal{ID: aggregate.ID, Reason: "One or more hosts contain instances in this zone"}
	}
	return nil
}

func (a *Aggregates) checkServersKeepZone(id int, from, to *string, change string) error {
	count := a.compute.placedServers()
	if count == 0 || pythonZone(from) == pythonZone(to) {
		return nil
	}
	return &AggregateRefusal{ID: id, Reason: fmt.Sprintf("The host cannot be %s the aggregate as the "+
		"availability zone of the host would change from '%s' to '%s' but the host already has %d instance(s). "+
		"Changing the AZ of an existing instance is not supported by this action. Move the instances away from "+
		"this host then try again. If you need to move the instances between AZs then you can use "+
		"shelve_offload and unshelve to achieve this.", change, pythonZone(from), pythonZone(to), count)}
}

func (a *Aggregates) Delete(id int) error {
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()

	store := &a.compute.aggregates
	aggregate, ok := store.find(id)
	if !ok {
		return ErrAggregateNotFound
	}
	if len(aggregate.Hosts) > 0 {
		return &AggregateRefusal{ID: id, Reason: "Host aggregate is not empty"}
	}
	store.records = slices.DeleteFunc(store.records, func(aggregate *domain.Aggregate) bool {
		return aggregate.ID == id
	})
	return nil
}

func (s *aggregateStore) find(id int) (*domain.Aggregate, bool) {
	for _, aggregate := range s.records {
		if aggregate.ID == id {
			return aggregate, true
		}
	}
	return nil, false
}

func (s *aggregateStore) nameTaken(name string, except int) bool {
	return slices.ContainsFunc(s.records, func(aggregate *domain.Aggregate) bool {
		return aggregate.ID != except && aggregate.Name == name
	})
}

// zoneOfHost returns the zone that the aggregates other than except give the
// compute host, or nil.
func (s *aggregateStore) zoneOfHost(except int) *string {
	for _, aggregate := range s.records {
		zone, present := aggregate.Metadata[domain.AggregateZoneKey]
		if present && aggregate.ID != except && slices.Contains(aggregate.Hosts, ComputeHost) {
			return &zone
		}
	}
	return nil
}

func (s *aggregateStore) removeHost() {
	for _, aggregate := range s.records {
		aggregate.Hosts = slices.DeleteFunc(aggregate.Hosts, func(member string) bool { return member == ComputeHost })
	}
	s.refreshHostZone()
}

func (s *aggregateStore) refreshHostZone() {
	s.hostZone.Store(s.zoneOfHost(0))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/availability_zones.py#L44-L86
func (s *Service) hostZone() string {
	if zone := s.aggregates.hostZone.Load(); zone != nil {
		return *zone
	}
	return DefaultAvailabilityZone
}

func (s *Service) placedServers() int {
	count := 0
	for _, record := range s.servers {
		if record.server.Placed {
			count++
		}
	}
	return count
}

func pythonZone(zone *string) string {
	if zone == nil {
		return "None"
	}
	return *zone
}

func cloneAggregate(aggregate *domain.Aggregate) domain.Aggregate {
	clone := *aggregate
	clone.Metadata = maps.Clone(aggregate.Metadata)
	clone.Hosts = slices.Clone(aggregate.Hosts)
	if aggregate.UpdatedAt != nil {
		updated := *aggregate.UpdatedAt
		clone.UpdatedAt = &updated
	}
	return clone
}
