// Package placement keeps resource providers, their inventories, and the
// allocations against them in memory.
package placement

import (
	"slices"
	"strings"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

type Service struct {
	mu        sync.Mutex
	now       func() time.Time
	newID     func() string
	providers []*provider
	consumers []*consumer
	classes   []namedRecord
	traits    []namedRecord
	hosts     map[string]hostReport
}

// namedRecord is a resource class or trait. Standard records come first.
type namedRecord struct {
	name       string
	modifiedAt time.Time
}

func (r namedRecord) standard() bool { return !strings.HasPrefix(r.name, domain.CustomPrefix) }

type provider struct {
	domain.ResourceProvider
	parent      *provider
	inventories []domain.Inventory
	traits      []string
	aggregates  []string
}

func (p *provider) root() *provider {
	for p.parent != nil {
		p = p.parent
	}
	return p
}

func (p *provider) view() domain.ResourceProvider {
	view := p.ResourceProvider
	view.RootUUID = p.root().UUID
	if p.parent != nil {
		view.ParentUUID = p.parent.UUID
	}
	return view
}

func (p *provider) inventory(class string) (*domain.Inventory, bool) {
	index := slices.IndexFunc(p.inventories, func(inventory domain.Inventory) bool {
		return inventory.ResourceClass == class
	})
	if index < 0 {
		return nil, false
	}
	return &p.inventories[index], true
}

type consumer struct {
	domain.Consumer
	allocations []allocation
}

type allocation struct {
	provider  *provider
	class     string
	used      int
	createdAt time.Time
}

// New creates a service that knows the standard resource classes and traits.
func New(now func() time.Time, newID func() string) *Service {
	s := &Service{now: now, newID: newID}
	s.Reset()
	return s
}

// Reset drops everything but the standard resource classes and traits.
func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	started := s.now().UTC()
	s.providers, s.consumers, s.hosts = nil, nil, nil
	s.classes = standardRecords(domain.StandardResourceClasses, started)
	s.traits = standardRecords(domain.StandardTraits(), started)
}

func standardRecords(names []string, at time.Time) []namedRecord {
	records := make([]namedRecord, len(names))
	for i, name := range names {
		records[i] = namedRecord{name: name, modifiedAt: at}
	}
	return records
}

func findRecord(records []namedRecord, name string) (int, bool) {
	index := slices.IndexFunc(records, func(record namedRecord) bool { return record.name == name })
	return index, index >= 0
}

func (s *Service) find(uuid string) (*provider, bool) {
	index := slices.IndexFunc(s.providers, func(p *provider) bool { return p.UUID == uuid })
	if index < 0 {
		return nil, false
	}
	return s.providers[index], true
}

func (s *Service) require(uuid string) (*provider, error) {
	found, ok := s.find(uuid)
	if !ok {
		return nil, providerNotFound(uuid)
	}
	return found, nil
}

// bump increments the generation that guards a provider's inventory, traits,
// aggregates and allocations.
func (s *Service) bump(p *provider) {
	p.Generation++
	p.UpdatedAt = s.now().UTC()
}

func (s *Service) checkClass(name string) error {
	if _, ok := findRecord(s.classes, name); !ok {
		return resourceClassNotFound(name)
	}
	return nil
}

func (s *Service) checkTraits(names []string) error {
	for _, name := range names {
		if _, ok := findRecord(s.traits, name); !ok {
			return traitNotFound(name)
		}
	}
	return nil
}

// used is the total of the allocations of a class on a provider.
func (s *Service) used(p *provider, class string, except ...*consumer) (total int, any bool) {
	for _, owner := range s.consumers {
		if slices.Contains(except, owner) {
			continue
		}
		for _, held := range owner.allocations {
			if held.provider == p && held.class == class {
				total, any = total+held.used, true
			}
		}
	}
	return total, any
}
