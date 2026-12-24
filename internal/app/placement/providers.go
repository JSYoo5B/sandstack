package placement

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

// NewProvider describes a provider to create. An empty UUID is generated.
type NewProvider struct {
	UUID       string
	Name       string
	ParentUUID *string
}

// Provider returns the provider with exactly this UUID.
func (s *Service) Provider(uuid string) (domain.ResourceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	found, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, err
	}
	return found.view(), nil
}

// CreateProvider adds a provider, below its parent if the request names one.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/resource_provider.py#L586-L765
func (s *Service) CreateProvider(request NewProvider) (domain.ResourceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if request.UUID == "" {
		request.UUID = s.newID()
	}
	if request.Name == "" {
		return domain.ResourceProvider{UUID: request.UUID}, providerAction("create", "name is required")
	}
	created := s.now().UTC()
	record := &provider{ResourceProvider: domain.ResourceProvider{
		UUID: request.UUID, Name: request.Name, CreatedAt: created,
	}}
	if request.ParentUUID != nil {
		if *request.ParentUUID == request.UUID {
			return record.ResourceProvider, providerAction("create",
				"parent provider UUID cannot be same as UUID. "+
					"Please set parent provider UUID to None if there is no parent.")
		}
		parent, ok := s.find(*request.ParentUUID)
		if !ok {
			return record.ResourceProvider, providerAction("create", "parent provider UUID does not exist.")
		}
		record.parent = parent
	} else {
		// Placement updates a new root provider to point at itself.
		record.UpdatedAt = created
	}
	var duplicates []string
	if _, ok := s.find(request.UUID); ok {
		duplicates = append(duplicates, "uuid: "+request.UUID)
	}
	if s.nameTaken(request.Name, nil) {
		duplicates = append(duplicates, "name: "+request.Name)
	}
	if len(duplicates) > 0 {
		return record.ResourceProvider, failure(ErrProviderExists, "%s", strings.Join(duplicates, ", "))
	}
	s.providers = append(s.providers, record)
	return record.view(), nil
}

func (s *Service) nameTaken(name string, except *provider) bool {
	return slices.ContainsFunc(s.providers, func(p *provider) bool { return p != except && p.Name == name })
}

// ProviderUpdate renames a provider. SetParent moves it as well, to the root
// of its own tree when ParentUUID is nil.
type ProviderUpdate struct {
	Name       string
	SetParent  bool
	ParentUUID *string
	// AllowReparent also lets a provider leave the parent it has.
	AllowReparent bool
}

// UpdateProvider renames or moves a provider without changing its generation.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/resource_provider.py#L820-L925
func (s *Service) UpdateProvider(uuid string, update ProviderUpdate) (domain.ResourceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, err
	}
	parent := record.parent
	if update.SetParent {
		if parent, err = s.newParent(record, update); err != nil {
			return domain.ResourceProvider{}, err
		}
	}
	if s.nameTaken(update.Name, record) {
		return domain.ResourceProvider{}, failure(ErrProviderExists, "%s", update.Name)
	}
	if record.Name != update.Name || record.parent != parent {
		record.Name, record.parent, record.UpdatedAt = update.Name, parent, s.now().UTC()
	}
	return record.view(), nil
}

func (s *Service) newParent(record *provider, update ProviderUpdate) (*provider, error) {
	if update.ParentUUID == nil {
		if record.parent != nil && !update.AllowReparent {
			return nil, providerAction("update", "un-parenting a provider is not currently allowed.")
		}
		return nil, nil
	}
	parent, ok := s.find(*update.ParentUUID)
	if !ok {
		return nil, providerAction("create", "parent provider UUID does not exist.")
	}
	if record.parent != nil && record.parent != parent && !update.AllowReparent {
		return nil, providerAction("update", "re-parenting a provider is not currently allowed.")
	}
	for ancestor := parent; ancestor != nil; ancestor = ancestor.parent {
		if ancestor == record {
			return nil, providerAction("update", "creating loop in the provider tree is not allowed.")
		}
	}
	return parent, nil
}

// DeleteProvider removes a provider that has neither children nor allocations.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/resource_provider.py#L767-L818
func (s *Service) DeleteProvider(uuid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return err
	}
	return s.remove(record)
}

func (s *Service) remove(record *provider) error {
	if slices.ContainsFunc(s.providers, func(p *provider) bool { return p.parent == record }) {
		return failure(ErrProviderHasChildren, "Cannot delete resource provider that is a parent of another. "+
			"Delete child providers first.")
	}
	for _, owner := range s.consumers {
		if slices.ContainsFunc(owner.allocations, func(held allocation) bool { return held.provider == record }) {
			return failure(ErrProviderInUse, "Resource provider has allocations.")
		}
	}
	s.providers = slices.DeleteFunc(s.providers, func(p *provider) bool { return p == record })
	return nil
}

// ResourceAmount is an amount of one resource class.
type ResourceAmount struct {
	Class  string
	Amount int
}

// ProviderFilter selects providers. The members of each inner list are
// alternatives, and every list must match. An empty field does not filter.
type ProviderFilter struct {
	Name                string
	UUID                string
	InTree              string
	MemberOf            [][]string
	ForbiddenAggregates []string
	Required            [][]string
	ForbiddenTraits     []string
	Resources           []ResourceAmount
}

// Providers lists the matching providers in creation order.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/resource_provider.py#L972-L1101
func (s *Service) Providers(filter ProviderFilter) ([]domain.ResourceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	matching := slices.DeleteFunc(slices.Clone(s.providers), func(p *provider) bool {
		return filter.Name != "" && p.Name != filter.Name || filter.UUID != "" && p.UUID != filter.UUID
	})
	keep := func(match func(*provider) bool) {
		matching = slices.DeleteFunc(matching, func(p *provider) bool { return !match(p) })
	}
	if filter.InTree != "" {
		member, ok := s.find(filter.InTree)
		if !ok {
			return nil, nil
		}
		keep(func(p *provider) bool { return p.root() == member.root() })
	}
	for _, alternatives := range filter.Required {
		if err := s.checkTraits(alternatives); err != nil {
			return nil, err
		}
	}
	if len(filter.Required) > 0 && !slices.ContainsFunc(s.providers, hasAllOf(filter.Required)) {
		return nil, nil
	}
	keep(hasAllOf(filter.Required))
	if err := s.checkTraits(filter.ForbiddenTraits); err != nil {
		return nil, err
	}
	keep(func(p *provider) bool { return !intersects(p.traits, filter.ForbiddenTraits) })
	if len(filter.MemberOf) > 0 && !slices.ContainsFunc(s.providers, inAllOf(filter.MemberOf)) {
		return nil, nil
	}
	keep(inAllOf(filter.MemberOf))
	keep(func(p *provider) bool { return !intersects(p.aggregates, filter.ForbiddenAggregates) })
	for _, wanted := range filter.Resources {
		if err := s.checkClass(wanted.Class); err != nil {
			return nil, err
		}
		keep(func(p *provider) bool { return s.hasRoom(p, wanted) })
	}
	views := make([]domain.ResourceProvider, len(matching))
	for i, p := range matching {
		views[i] = p.view()
	}
	return views, nil
}

func (s *Service) hasRoom(p *provider, wanted ResourceAmount) bool {
	inventory, ok := p.inventory(wanted.Class)
	if !ok || !inventory.Permits(wanted.Amount) {
		return false
	}
	used, _ := s.used(p, wanted.Class)
	return inventory.Fits(used, wanted.Amount)
}

func hasAllOf(required [][]string) func(*provider) bool {
	return func(p *provider) bool { return satisfies(p.traits, required) }
}

func inAllOf(memberOf [][]string) func(*provider) bool {
	return func(p *provider) bool { return satisfies(p.aggregates, memberOf) }
}

func satisfies(held []string, required [][]string) bool {
	return !slices.ContainsFunc(required, func(alternatives []string) bool { return !intersects(held, alternatives) })
}

func intersects(a, b []string) bool {
	return slices.ContainsFunc(a, func(value string) bool { return slices.Contains(b, value) })
}

// Aggregates returns the provider and the UUIDs of its aggregates.
func (s *Service) Aggregates(uuid string) (domain.ResourceProvider, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, nil, err
	}
	return record.view(), slices.Clone(record.aggregates), nil
}

// SetAggregates replaces the provider's aggregates. A nil generation neither
// checks nor increments the provider's generation.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/resource_provider.py#L351-L402
func (s *Service) SetAggregates(
	uuid string, aggregates []string, generation *int,
) (domain.ResourceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, err
	}
	if generation != nil && *generation != record.Generation {
		return domain.ResourceProvider{}, ErrProviderGeneration
	}
	record.aggregates = slices.Clone(aggregates)
	if generation != nil {
		s.bump(record)
	}
	return record.view(), nil
}
