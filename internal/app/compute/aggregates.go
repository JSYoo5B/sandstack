package compute

import (
	"errors"
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	ErrAggregateNotFound   = errors.New("aggregate not found")
	ErrAggregateNameExists = errors.New("aggregate name exists")
	ErrAggregateEmptyZone  = errors.New("aggregate availability zone is empty")
)

type aggregateStore struct {
	records []*domain.Aggregate
	lastID  int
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
		Metadata: map[string]string{}, CreatedAt: a.compute.now().UTC(),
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
	if update.Zone == "" {
		return cloneAggregate(aggregate), ErrAggregateEmptyZone
	}
	aggregate.Metadata[domain.AggregateZoneKey] = update.Zone
	updated := cloneAggregate(aggregate)
	updated.UpdatedAt = &now
	return updated, nil
}

func (a *Aggregates) Delete(id int) error {
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()

	store := &a.compute.aggregates
	if _, ok := store.find(id); !ok {
		return ErrAggregateNotFound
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

func cloneAggregate(aggregate *domain.Aggregate) domain.Aggregate {
	clone := *aggregate
	clone.Metadata = maps.Clone(aggregate.Metadata)
	if aggregate.UpdatedAt != nil {
		updated := *aggregate.UpdatedAt
		clone.UpdatedAt = &updated
	}
	return clone
}
