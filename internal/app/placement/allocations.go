package placement

import (
	"slices"
	"strconv"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

// IncompleteConsumerID stands in for the project and user of a consumer whose
// request names neither.
const IncompleteConsumerID = "00000000-0000-0000-0000-000000000000"

// ProviderResources is what a consumer asks of one provider.
type ProviderResources struct {
	ProviderUUID string
	Resources    []ResourceAmount
}

// ConsumerAllocations replaces everything that a consumer holds. No Providers
// removes its allocations.
type ConsumerAllocations struct {
	ConsumerUUID string
	ProjectID    string
	UserID       string
	// Type is the consumer type, or empty in requests that cannot name one.
	Type string
	// Generation is the generation that the caller expects, or nil for a
	// consumer that must not exist.
	Generation *int
	Providers  []ProviderResources
}

// GenerationRule decides whether a consumer's generation must match.
type GenerationRule bool

const (
	IgnoreGeneration GenerationRule = false
	MatchGeneration  GenerationRule = true
)

type pendingConsumer struct {
	record  *consumer
	created bool
	request ConsumerAllocations
}

type pendingAllocation struct {
	consumer *consumer
	allocation
}

// ConsumerAllocations lists the allocations of a consumer. An unknown consumer
// has none.
func (s *Service) ConsumerAllocations(consumerUUID string) []domain.Allocation {
	s.mu.Lock()
	defer s.mu.Unlock()

	owner, ok := s.findConsumer(consumerUUID)
	if !ok {
		return nil
	}
	return owner.views(func(allocation) bool { return true })
}

// ProviderAllocations returns the provider and the allocations against it.
func (s *Service) ProviderAllocations(uuid string) (domain.ResourceProvider, []domain.Allocation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, nil, err
	}
	var held []domain.Allocation
	for _, owner := range s.consumers {
		held = append(held, owner.views(func(a allocation) bool { return a.provider == record })...)
	}
	return record.view(), held, nil
}

func (c *consumer) views(match func(allocation) bool) []domain.Allocation {
	var views []domain.Allocation
	for _, held := range c.allocations {
		if match(held) {
			views = append(views, domain.Allocation{
				ProviderUUID: held.provider.UUID, ProviderGeneration: held.provider.Generation,
				Consumer: c.Consumer, ResourceClass: held.class, Used: held.used, CreatedAt: held.createdAt,
			})
		}
	}
	return views
}

// ReplaceAllocations replaces the allocations of every consumer in the request,
// or of none if one of them does not fit.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handlers/allocation.py#L525-L589
func (s *Service) ReplaceAllocations(requests []ConsumerAllocations, rule GenerationRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	consumers, err := s.ensureConsumers(requests, rule)
	if err != nil {
		return err
	}
	pending, err := s.resolveAllocations(consumers)
	if err != nil {
		return err
	}
	if err := s.commit(consumers, pending); err != nil {
		s.dropCreated(consumers)
		return err
	}
	return nil
}

// DeleteAllocations removes everything that a consumer holds. The generations
// of the providers stay.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation.py#L558-L564
func (s *Service) DeleteAllocations(consumerUUID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	owner, ok := s.findConsumer(consumerUUID)
	if !ok || len(owner.allocations) == 0 {
		return failure(ErrNotFound, "No allocations for consumer '%s'", consumerUUID)
	}
	s.dropConsumer(owner)
	return nil
}

func (s *Service) findConsumer(uuid string) (*consumer, bool) {
	index := slices.IndexFunc(s.consumers, func(c *consumer) bool { return c.UUID == uuid })
	if index < 0 {
		return nil, false
	}
	return s.consumers[index], true
}

func (s *Service) dropConsumer(owner *consumer) {
	s.consumers = slices.DeleteFunc(s.consumers, func(c *consumer) bool { return c == owner })
}

func (s *Service) dropCreated(consumers []pendingConsumer) {
	for _, pending := range consumers {
		if pending.created {
			s.dropConsumer(pending.record)
		}
	}
}

// ensureConsumers creates the records of new consumers before anything else is
// checked, as Placement does in transactions of their own.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handlers/util.py#L105-L188
func (s *Service) ensureConsumers(
	requests []ConsumerAllocations, rule GenerationRule,
) ([]pendingConsumer, error) {
	var consumers []pendingConsumer
	for _, request := range requests {
		if request.ProjectID == "" {
			request.ProjectID, request.UserID = IncompleteConsumerID, IncompleteConsumerID
		}
		record, exists := s.findConsumer(request.ConsumerUUID)
		if rule == MatchGeneration {
			if err := checkConsumerGeneration(record, request.Generation); err != nil {
				s.dropCreated(consumers)
				return nil, err
			}
		}
		if !exists {
			record = &consumer{Consumer: domain.Consumer{
				UUID: request.ConsumerUUID, ProjectID: request.ProjectID, UserID: request.UserID, Type: request.Type,
			}}
			s.consumers = append(s.consumers, record)
		}
		consumers = append(consumers, pendingConsumer{record: record, created: !exists, request: request})
	}
	return consumers, nil
}

func checkConsumerGeneration(record *consumer, given *int) error {
	got := "None"
	if given != nil {
		got = strconv.Itoa(*given)
	}
	switch {
	case record == nil && given != nil:
		return failure(ErrConsumerGeneration, "consumer generation conflict - expected null but got %s", got)
	case record != nil && (given == nil || *given != record.Generation):
		return failure(ErrConsumerGeneration,
			"consumer generation conflict - expected %d but got %s", record.Generation, got)
	}
	return nil
}

// resolveAllocations finds the providers of the requested allocations. An
// unknown one leaves the records of new consumers behind without allocations,
// because Placement raises that error outside the code that removes them.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handlers/allocation.py#L418-L453
func (s *Service) resolveAllocations(consumers []pendingConsumer) ([]pendingAllocation, error) {
	now := s.now().UTC()
	var pending []pendingAllocation
	for _, owner := range consumers {
		if len(owner.request.Providers) == 0 {
			for _, held := range owner.record.allocations {
				held.used = 0
				pending = append(pending, pendingAllocation{consumer: owner.record, allocation: held})
			}
			continue
		}
		for _, wanted := range owner.request.Providers {
			target, ok := s.find(wanted.ProviderUUID)
			if !ok {
				return nil, failure(ErrUnknownProvider,
					"Allocation for resource provider '%s' that does not exist.", wanted.ProviderUUID)
			}
			for _, resource := range wanted.Resources {
				pending = append(pending, pendingAllocation{consumer: owner.record, allocation: allocation{
					provider: target, class: resource.Class, used: resource.Amount, createdAt: now,
				}})
			}
		}
	}
	return pending, nil
}

// commit writes the allocations once all of them fit. It increments the
// generation of each provider and consumer among them once.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation.py#L366-L447
func (s *Service) commit(consumers []pendingConsumer, pending []pendingAllocation) error {
	var replaced []*consumer
	for _, entry := range pending {
		if !slices.Contains(replaced, entry.consumer) {
			replaced = append(replaced, entry.consumer)
		}
	}
	if err := s.checkCapacity(pending, replaced); err != nil {
		return err
	}
	for _, owner := range consumers {
		owner.record.ProjectID, owner.record.UserID = owner.request.ProjectID, owner.request.UserID
		if owner.request.Type != "" {
			owner.record.Type = owner.request.Type
		}
	}
	for _, owner := range replaced {
		owner.allocations = nil
		owner.Generation++
	}
	var providers []*provider
	for _, entry := range pending {
		if !slices.Contains(providers, entry.provider) {
			providers = append(providers, entry.provider)
			s.bump(entry.provider)
		}
		if entry.used > 0 {
			entry.consumer.allocations = append(entry.consumer.allocations, entry.allocation)
		}
	}
	for _, owner := range replaced {
		if len(owner.allocations) == 0 {
			s.dropConsumer(owner)
		}
	}
	return nil
}

type inventoryKey struct {
	provider *provider
	class    string
}

// checkCapacity compares the allocations with the inventories once those of the
// replaced consumers are gone. A smaller excess than before is accepted.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation.py#L101-L261
func (s *Service) checkCapacity(pending []pendingAllocation, replaced []*consumer) error {
	var classes []string
	for _, entry := range pending {
		if err := s.checkClass(entry.class); err != nil {
			return err
		}
		if !slices.Contains(classes, entry.class) {
			classes = append(classes, entry.class)
		}
	}
	var missing []string
	for _, entry := range pending {
		if !slices.ContainsFunc(classes, func(class string) bool {
			_, ok := entry.provider.inventory(class)
			return ok
		}) && !slices.Contains(missing, entry.provider.UUID) {
			missing = append(missing, entry.provider.UUID)
		}
	}
	if len(missing) > 0 {
		return failure(ErrInvalidInventory, "Inventory for '%s' on resource provider '%s' invalid.",
			strings.Join(classes, ", "), strings.Join(missing, ", "))
	}
	needed := map[inventoryKey]int{}
	for _, entry := range pending {
		if entry.used == 0 {
			continue
		}
		class, uuid := entry.class, entry.provider.UUID
		inventory, ok := entry.provider.inventory(class)
		if !ok {
			return failure(ErrInvalidInventory, "Inventory for '%s' on resource provider '%s' invalid.", class, uuid)
		}
		if !inventory.Permits(entry.used) {
			return failure(ErrInvalidInventory, "Unable to create allocation for '%s' on resource provider '%s'. "+
				"The requested amount would violate inventory constraints.", class, uuid)
		}
		key := inventoryKey{provider: entry.provider, class: class}
		needed[key] += entry.used
		others, _ := s.used(entry.provider, class, replaced...)
		if inventory.Fits(others, needed[key]) {
			continue
		}
		if previous, any := s.used(entry.provider, class); any && others+needed[key] <= previous {
			continue
		}
		return failure(ErrInvalidInventory, "Unable to create allocation for '%s' on resource provider '%s'. "+
			"The requested amount would exceed the capacity.", class, uuid)
	}
	return nil
}

// ProviderInventories replaces the inventories of one provider in a reshape.
type ProviderInventories struct {
	ProviderUUID string
	Generation   int
	Inventories  []domain.Inventory
}

// checkReshape refuses inventories of a missing or changed provider, which
// Placement does before it reads the rest of the request.
func (s *Service) checkReshape(inventories []ProviderInventories) error {
	for _, wanted := range inventories {
		record, ok := s.find(wanted.ProviderUUID)
		if !ok {
			return failure(ErrReshapedProviderNotFound, "Resource provider %s in inventories not found: "+
				"No resource provider with uuid %s found", wanted.ProviderUUID, wanted.ProviderUUID)
		}
		if record.Generation != wanted.Generation {
			return failure(ErrProviderGeneration, "resource provider generation conflict for provider %s: "+
				"actual: %d, given: %d", wanted.ProviderUUID, record.Generation, wanted.Generation)
		}
	}
	return nil
}

// Reshape moves inventories and the allocations against them between providers
// at once. In between, a provider offers its old inventories and the new ones.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/reshaper.py#L27-L112
func (s *Service) Reshape(inventories []ProviderInventories, requests []ConsumerAllocations) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.checkReshape(inventories); err != nil {
		return err
	}
	consumers, err := s.ensureConsumers(requests, MatchGeneration)
	if err != nil {
		return err
	}
	pending, err := s.resolveAllocations(consumers)
	if err != nil {
		return err
	}
	undo := s.snapshot(inventories, consumers, pending)
	if err := s.reshape(inventories, consumers, pending); err != nil {
		undo()
		s.dropCreated(consumers)
		return err
	}
	return nil
}

func (s *Service) reshape(
	inventories []ProviderInventories, consumers []pendingConsumer, pending []pendingAllocation,
) error {
	for _, wanted := range inventories {
		record, _ := s.find(wanted.ProviderUUID)
		interim := slices.DeleteFunc(slices.Clone(record.inventories), func(held domain.Inventory) bool {
			return slices.ContainsFunc(wanted.Inventories, func(inventory domain.Inventory) bool {
				return inventory.ResourceClass == held.ResourceClass
			})
		})
		if len(wanted.Inventories) == 0 {
			continue
		}
		if err := s.replaceInventories(record, append(interim, wanted.Inventories...)); err != nil {
			return err
		}
	}
	if err := s.commit(consumers, pending); err != nil {
		return err
	}
	for _, wanted := range inventories {
		record, _ := s.find(wanted.ProviderUUID)
		if err := s.replaceInventories(record, wanted.Inventories); err != nil {
			return err
		}
	}
	return nil
}

// snapshot returns a function that restores what a failed reshape changed.
func (s *Service) snapshot(
	inventories []ProviderInventories, consumers []pendingConsumer, pending []pendingAllocation,
) func() {
	type state struct {
		generation  int
		updatedAt   time.Time
		inventories []domain.Inventory
	}
	providers := map[*provider]state{}
	remember := func(p *provider) {
		providers[p] = state{p.Generation, p.UpdatedAt, slices.Clone(p.inventories)}
	}
	for _, wanted := range inventories {
		record, _ := s.find(wanted.ProviderUUID)
		remember(record)
	}
	for _, entry := range pending {
		remember(entry.provider)
	}
	owners := slices.Clone(s.consumers)
	held := map[*consumer]consumer{}
	for _, owner := range consumers {
		copied := *owner.record
		copied.allocations = slices.Clone(copied.allocations)
		held[owner.record] = copied
	}
	return func() {
		for p, before := range providers {
			p.Generation, p.UpdatedAt, p.inventories = before.generation, before.updatedAt, before.inventories
		}
		s.consumers = owners
		for owner, before := range held {
			*owner = before
		}
	}
}
