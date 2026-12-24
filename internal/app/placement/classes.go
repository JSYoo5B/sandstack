package placement

import (
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

// Named is a resource class or trait with the time of its last change.
type Named struct {
	Name       string
	ModifiedAt time.Time
}

func (r namedRecord) view() Named { return Named{Name: r.name, ModifiedAt: r.modifiedAt} }

func views(records []namedRecord) []Named {
	named := make([]Named, len(records))
	for i, record := range records {
		named[i] = record.view()
	}
	return named
}

func (s *Service) ResourceClasses() []Named {
	s.mu.Lock()
	defer s.mu.Unlock()

	return views(s.classes)
}

func (s *Service) ResourceClass(name string) (Named, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := findRecord(s.classes, name)
	if !ok {
		return Named{}, resourceClassNotFound(name)
	}
	return s.classes[index].view(), nil
}

// CreateResourceClass adds a class whose name starts with the custom prefix.
func (s *Service) CreateResourceClass(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := findRecord(s.classes, name); ok {
		return failure(ErrResourceClassExists, "Resource class %s already exists.", name)
	}
	s.classes = append(s.classes, namedRecord{name: name, modifiedAt: s.now().UTC()})
	return nil
}

// RenameResourceClass renames a custom class wherever it is in use.
func (s *Service) RenameResourceClass(name, newName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := findRecord(s.classes, name)
	if !ok {
		return resourceClassNotFound(name)
	}
	if s.classes[index].standard() {
		return failure(ErrResourceClassStandard, "Cannot update standard resource class %s.", newName)
	}
	if newName == name {
		return nil
	}
	if _, taken := findRecord(s.classes, newName); taken {
		return failure(ErrResourceClassExists, "Resource class %s already exists.", newName)
	}
	s.classes[index] = namedRecord{name: newName, modifiedAt: s.now().UTC()}
	for _, p := range s.providers {
		if inventory, held := p.inventory(name); held {
			inventory.ResourceClass = newName
		}
	}
	for _, owner := range s.consumers {
		for i := range owner.allocations {
			if owner.allocations[i].class == name {
				owner.allocations[i].class = newName
			}
		}
	}
	return nil
}

func (s *Service) DeleteResourceClass(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := findRecord(s.classes, name)
	if !ok {
		return resourceClassNotFound(name)
	}
	if s.classes[index].standard() {
		return failure(ErrResourceClassStandard, "Cannot delete standard resource class %s.", name)
	}
	if slices.ContainsFunc(s.providers, func(p *provider) bool {
		_, offered := p.inventory(name)
		return offered
	}) {
		return failure(ErrResourceClassInUse,
			"Cannot delete resource class %s. Class is in use in inventory.", name)
	}
	s.classes = slices.Delete(s.classes, index, index+1)
	return nil
}

// TraitFilter selects traits. A nil field does not filter.
type TraitFilter struct {
	Names      []string
	Prefix     *string
	Associated *bool
}

func (s *Service) Traits(filter TraitFilter) []Named {
	s.mu.Lock()
	defer s.mu.Unlock()

	var matching []namedRecord
	for _, trait := range s.traits {
		if filter.Names != nil && !slices.Contains(filter.Names, trait.name) ||
			filter.Prefix != nil && !strings.HasPrefix(trait.name, *filter.Prefix) ||
			filter.Associated != nil && *filter.Associated != s.traitInUse(trait.name) {
			continue
		}
		matching = append(matching, trait)
	}
	return views(matching)
}

func (s *Service) traitInUse(name string) bool {
	return slices.ContainsFunc(s.providers, func(p *provider) bool { return slices.Contains(p.traits, name) })
}

func (s *Service) Trait(name string) (Named, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := findRecord(s.traits, name)
	if !ok {
		return Named{}, traitNotFound(name)
	}
	return s.traits[index].view(), nil
}

// EnsureTrait creates a custom trait unless it exists.
func (s *Service) EnsureTrait(name string) (trait Named, created bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if index, ok := findRecord(s.traits, name); ok {
		return s.traits[index].view(), false
	}
	record := namedRecord{name: name, modifiedAt: s.now().UTC()}
	s.traits = append(s.traits, record)
	return record.view(), true
}

func (s *Service) DeleteTrait(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := findRecord(s.traits, name)
	if !ok {
		return traitNotFound(name)
	}
	if s.traits[index].standard() {
		return failure(ErrTraitStandard, "Cannot delete standard trait %s.", name)
	}
	if s.traitInUse(name) {
		return failure(ErrTraitInUse, "The trait %s is in use by a resource provider.", name)
	}
	s.traits = slices.Delete(s.traits, index, index+1)
	return nil
}

// ProviderTraits returns the provider and its traits.
func (s *Service) ProviderTraits(uuid string) (domain.ResourceProvider, []Named, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, nil, err
	}
	return record.view(), s.namedTraits(record.traits), nil
}

func (s *Service) namedTraits(names []string) []Named {
	return views(slices.DeleteFunc(slices.Clone(s.traits), func(trait namedRecord) bool {
		return !slices.Contains(names, trait.name)
	}))
}

// SetProviderTraits replaces the provider's traits. The generation goes up only
// if they change, and a nil generation skips the check.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/resource_provider.py#L446-L479
func (s *Service) SetProviderTraits(
	uuid string, names []string, generation *int,
) (domain.ResourceProvider, []Named, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, nil, err
	}
	if generation != nil && *generation != record.Generation {
		return domain.ResourceProvider{}, nil, ErrProviderGeneration
	}
	wanted := slices.Compact(slices.Sorted(slices.Values(names)))
	unknown := slices.DeleteFunc(slices.Clone(wanted), func(name string) bool {
		_, ok := findRecord(s.traits, name)
		return ok
	})
	if len(unknown) > 0 {
		return domain.ResourceProvider{}, nil,
			failure(ErrTraitNotFound, "No such trait %s", strings.Join(unknown, ", "))
	}
	if !slices.Equal(wanted, record.traits) {
		record.traits = wanted
		s.bump(record)
	}
	return record.view(), s.namedTraits(wanted), nil
}
