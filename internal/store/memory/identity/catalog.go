package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type records[T any] struct {
	items []T
	id    func(T) string
	clone func(T) T
}

func (c *records[T]) create(record T) bool {
	if _, exists := c.index(c.id(record)); exists {
		return false
	}
	c.items = append(c.items, c.clone(record))
	return true
}

func (c *records[T]) get(id string) (T, bool) {
	i, found := c.index(id)
	if !found {
		var zero T
		return zero, false
	}
	return c.clone(c.items[i]), true
}

func (c *records[T]) list() []T {
	return cloneAll(c.items, c.clone)
}

func (c *records[T]) update(record T) bool {
	i, found := c.index(c.id(record))
	if found {
		c.items[i] = c.clone(record)
	}
	return found
}

func (c *records[T]) delete(id string) bool {
	_, found := c.index(id)
	c.items = slices.DeleteFunc(c.items, func(item T) bool { return c.id(item) == id })
	return found
}

func (c *records[T]) index(id string) (int, bool) {
	return find(c.items, func(item T) bool { return c.id(item) == id })
}

type catalog struct {
	regions   records[domain.Region]
	services  records[domain.Service]
	endpoints records[domain.Endpoint]

	endpointGroups        records[domain.EndpointGroup]
	projectEndpoints      []domain.ProjectEndpoint
	projectEndpointGroups []domain.ProjectEndpointGroup
	policies              records[domain.Policy]
	policyAssociations    []domain.PolicyAssociation
}

func newCatalog() catalog {
	return catalog{
		regions:   records[domain.Region]{id: func(r domain.Region) string { return r.ID }, clone: domain.Region.Clone},
		services:  records[domain.Service]{id: func(s domain.Service) string { return s.ID }, clone: domain.Service.Clone},
		endpoints: records[domain.Endpoint]{id: func(e domain.Endpoint) string { return e.ID }, clone: domain.Endpoint.Clone},
		endpointGroups: records[domain.EndpointGroup]{
			id: func(g domain.EndpointGroup) string { return g.ID }, clone: domain.EndpointGroup.Clone,
		},
		policies: records[domain.Policy]{id: func(p domain.Policy) string { return p.ID }, clone: domain.Policy.Clone},
	}
}

func (r *Resources) CreateRegion(record domain.Region) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.regions.create(record)
}

func (r *Resources) GetRegion(id string) (domain.Region, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.regions.get(id)
}

func (r *Resources) ListRegions() []domain.Region {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.regions.list()
}

func (r *Resources) UpdateRegion(record domain.Region) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.regions.update(record)
}

func (r *Resources) DeleteRegion(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, found := r.catalog.regions.index(id); !found {
		return false
	}
	removed := map[string]bool{id: true}
	for pending := []string{id}; len(pending) > 0; pending = pending[1:] {
		for _, region := range r.catalog.regions.items {
			if region.ParentRegionID == pending[0] && !removed[region.ID] {
				removed[region.ID] = true
				pending = append(pending, region.ID)
			}
		}
	}
	for _, limit := range r.registeredLimits {
		if limit.RegionID != nil && removed[*limit.RegionID] {
			return false
		}
	}
	r.catalog.regions.items = slices.DeleteFunc(r.catalog.regions.items, func(region domain.Region) bool {
		return removed[region.ID]
	})
	return true
}

func (r *Resources) CreateService(record domain.Service) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.services.create(record)
}

func (r *Resources) GetService(id string) (domain.Service, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.services.get(id)
}

func (r *Resources) ListServices() []domain.Service {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.services.list()
}

func (r *Resources) UpdateService(record domain.Service) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.services.update(record)
}

func (r *Resources) DeleteService(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, limit := range r.registeredLimits {
		if limit.ServiceID == id {
			return false
		}
	}

	r.catalog.endpoints.items = slices.DeleteFunc(r.catalog.endpoints.items, func(endpoint domain.Endpoint) bool {
		return endpoint.ServiceID == id
	})
	return r.catalog.services.delete(id)
}

func (r *Resources) CreateEndpoint(record domain.Endpoint) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.endpoints.create(record)
}

func (r *Resources) GetEndpoint(id string) (domain.Endpoint, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.endpoints.get(id)
}

func (r *Resources) ListEndpoints() []domain.Endpoint {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.endpoints.list()
}

func (r *Resources) UpdateEndpoint(record domain.Endpoint) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.endpoints.update(record)
}

func (r *Resources) DeleteEndpoint(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.catalog.endpoints.delete(id)
}
