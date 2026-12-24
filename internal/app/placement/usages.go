package placement

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

const (
	// AllConsumerTypes groups the usages of every consumer together.
	AllConsumerTypes = "all"
	// UnknownConsumerType names the consumers without a type.
	UnknownConsumerType = "unknown"
)

// ProviderUsages returns the provider and what is allocated of each class in
// its inventory.
func (s *Service) ProviderUsages(uuid string) (domain.ResourceProvider, []ResourceAmount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, nil, err
	}
	usages := make([]ResourceAmount, len(record.inventories))
	for i, inventory := range record.inventories {
		used, _ := s.used(record, inventory.ResourceClass)
		usages[i] = ResourceAmount{Class: inventory.ResourceClass, Amount: used}
	}
	return record.view(), usages, nil
}

// TypeUsage is the usage of the consumers of one type.
type TypeUsage struct {
	ConsumerType  string
	ConsumerCount int
	Resources     []ResourceAmount
}

// UsageFilter selects the consumers of a project. An empty UserID or
// ConsumerType does not filter, and AllConsumerTypes puts every consumer in one
// group.
type UsageFilter struct {
	ProjectID    string
	UserID       string
	ConsumerType string
}

// Usages totals the allocations of a project by consumer type.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/usage.py#L83-L191
func (s *Service) Usages(filter UsageFilter) []TypeUsage {
	s.mu.Lock()
	defer s.mu.Unlock()

	var usages []TypeUsage
	for _, owner := range s.consumers {
		group := owner.Type
		if group == "" {
			group = UnknownConsumerType
		}
		switch filter.ConsumerType {
		case AllConsumerTypes:
			group = AllConsumerTypes
		case "", group:
		default:
			continue
		}
		if owner.ProjectID != filter.ProjectID || filter.UserID != "" && owner.UserID != filter.UserID ||
			len(owner.allocations) == 0 {
			continue
		}
		index := slices.IndexFunc(usages, func(usage TypeUsage) bool { return usage.ConsumerType == group })
		if index < 0 {
			index = len(usages)
			usages = append(usages, TypeUsage{ConsumerType: group})
		}
		usages[index].ConsumerCount++
		for _, held := range owner.allocations {
			usages[index].add(held.class, held.used)
		}
	}
	return usages
}

func (u *TypeUsage) add(class string, amount int) {
	for i := range u.Resources {
		if u.Resources[i].Class == class {
			u.Resources[i].Amount += amount
			return
		}
	}
	u.Resources = append(u.Resources, ResourceAmount{Class: class, Amount: amount})
}
