package placement

import (
	"slices"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

// CapacityRule decides which reserved amounts an inventory may have.
type CapacityRule bool

const (
	// ReservedBelowTotal refuses an inventory without capacity.
	ReservedBelowTotal CapacityRule = false
	// ReservedUpToTotal also accepts one that is reserved completely.
	ReservedUpToTotal CapacityRule = true
)

// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handlers/inventory.py#L161-L188
func (rule CapacityRule) check(uuid string, inventories []domain.Inventory) error {
	limit, relation := 1, "greater than or equal to"
	if rule == ReservedUpToTotal {
		limit, relation = 0, "greater than"
	}
	for _, inventory := range inventories {
		sign := inventory.Capacity().Sign()
		if sign < limit {
			return failure(ErrInvalidCapacity,
				"Invalid inventory for '%s' on resource provider '%s'. The reserved value is %s total.",
				inventory.ResourceClass, uuid, relation)
		}
	}
	return nil
}

// Inventories returns the provider and its inventories in creation order.
func (s *Service) Inventories(uuid string) (domain.ResourceProvider, []domain.Inventory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, nil, err
	}
	return record.view(), slices.Clone(record.inventories), nil
}

// AddInventory adds the inventory of a class that the provider does not offer.
func (s *Service) AddInventory(
	uuid string, inventory domain.Inventory, rule CapacityRule,
) (domain.ResourceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return domain.ResourceProvider{}, err
	}
	if err := rule.check(uuid, []domain.Inventory{inventory}); err != nil {
		return domain.ResourceProvider{}, err
	}
	if err := s.checkClass(inventory.ResourceClass); err != nil {
		return domain.ResourceProvider{}, err
	}
	if _, ok := record.inventory(inventory.ResourceClass); ok {
		return domain.ResourceProvider{}, ErrInventoryExists
	}
	record.store(inventory, s.now().UTC())
	s.bump(record)
	return record.view(), nil
}

// UpdateInventory replaces the inventory of a class, even below what is
// already allocated.
func (s *Service) UpdateInventory(
	uuid string, generation int, inventory domain.Inventory, rule CapacityRule,
) (domain.ResourceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.requireGeneration(uuid, generation)
	if err != nil {
		return domain.ResourceProvider{}, err
	}
	if err := rule.check(uuid, []domain.Inventory{inventory}); err != nil {
		return domain.ResourceProvider{}, err
	}
	if err := s.checkClass(inventory.ResourceClass); err != nil {
		return domain.ResourceProvider{}, err
	}
	if _, ok := record.inventory(inventory.ResourceClass); !ok {
		return domain.ResourceProvider{}, failure(ErrInventoryNotFound,
			"No inventory of class %s found.", inventory.ResourceClass)
	}
	record.store(inventory, s.now().UTC())
	s.bump(record)
	return record.view(), nil
}

// SetInventories replaces every inventory of the provider. The generation goes
// up even when nothing changes.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/resource_provider.py#L227-L273
func (s *Service) SetInventories(
	uuid string, generation int, inventories []domain.Inventory, rule CapacityRule,
) (domain.ResourceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.requireGeneration(uuid, generation)
	if err != nil {
		return domain.ResourceProvider{}, err
	}
	if err := rule.check(uuid, inventories); err != nil {
		return domain.ResourceProvider{}, err
	}
	if err := s.replaceInventories(record, inventories); err != nil {
		return domain.ResourceProvider{}, err
	}
	return record.view(), nil
}

// DeleteInventories removes every inventory of the provider.
func (s *Service) DeleteInventories(uuid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return err
	}
	return s.replaceInventories(record, nil)
}

func (s *Service) DeleteInventory(uuid, class string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.require(uuid)
	if err != nil {
		return err
	}
	if err := s.checkClass(class); err != nil {
		return err
	}
	if _, held := s.used(record, class); held {
		return inventoryInUse([]string{class}, uuid)
	}
	if _, ok := record.inventory(class); !ok {
		return failure(ErrInventoryNotFound, "No inventory of class %s found for delete", class)
	}
	record.drop(class)
	s.bump(record)
	return nil
}

func (s *Service) requireGeneration(uuid string, generation int) (*provider, error) {
	record, err := s.require(uuid)
	if err != nil {
		return nil, err
	}
	if record.Generation != generation {
		return nil, ErrProviderGeneration
	}
	return record, nil
}

func (s *Service) replaceInventories(record *provider, inventories []domain.Inventory) error {
	wanted := make([]string, len(inventories))
	for i, inventory := range inventories {
		if err := s.checkClass(inventory.ResourceClass); err != nil {
			return err
		}
		wanted[i] = inventory.ResourceClass
	}
	var removed, held []string
	for _, inventory := range record.inventories {
		if slices.Contains(wanted, inventory.ResourceClass) {
			continue
		}
		removed = append(removed, inventory.ResourceClass)
		if _, used := s.used(record, inventory.ResourceClass); used {
			held = append(held, inventory.ResourceClass)
		}
	}
	if len(held) > 0 {
		slices.SortFunc(held, func(a, b string) int {
			first, _ := findRecord(s.classes, a)
			second, _ := findRecord(s.classes, b)
			return first - second
		})
		return inventoryInUse(held, record.UUID)
	}
	record.drop(removed...)
	now := s.now().UTC()
	for _, inventory := range inventories {
		record.store(inventory, now)
	}
	s.bump(record)
	return nil
}

func (p *provider) store(inventory domain.Inventory, now time.Time) {
	existing, ok := p.inventory(inventory.ResourceClass)
	if !ok {
		inventory.CreatedAt, inventory.UpdatedAt = now, time.Time{}
		p.inventories = append(p.inventories, inventory)
		return
	}
	inventory.CreatedAt, inventory.UpdatedAt = existing.CreatedAt, now
	*existing = inventory
}

func (p *provider) drop(classes ...string) {
	p.inventories = slices.DeleteFunc(p.inventories, func(inventory domain.Inventory) bool {
		return slices.Contains(classes, inventory.ResourceClass)
	})
}
