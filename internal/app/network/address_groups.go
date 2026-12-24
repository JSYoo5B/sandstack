package network

import (
	"errors"
	"slices"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrAddressGroupNotFound = errors.New("address group not found")
	ErrAddressGroupInUse    = errors.New("address group is in use")
)

type AddressGroupLookupError struct{ ID string }

func (e *AddressGroupLookupError) Error() string { return ErrAddressGroupNotFound.Error() }
func (e *AddressGroupLookupError) Unwrap() error { return ErrAddressGroupNotFound }

type AddressesExistError struct {
	Addresses []string
}

func (e *AddressesExistError) Error() string { return "addresses already exist in the address group" }

type AddressesMissingError struct {
	Addresses []string
}

func (e *AddressesMissingError) Error() string { return "addresses not found in the address group" }

type AddressGroupCreate struct {
	Name        string
	Description string
	Addresses   []string
}

type AddressGroupUpdate struct {
	Name        *string
	Description *string
}

type AddressGroupListFilter struct {
	IDs          []string
	Names        []string
	Descriptions []string
	Revisions    RevisionFilter
	ProjectIDs   []string
	TenantIDs    []string
	AllProjects  bool
}

func (f AddressGroupListFilter) matches(group domain.AddressGroup) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, group.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, group.Name)) &&
		(len(f.Descriptions) == 0 || slices.Contains(f.Descriptions, group.Description)) &&
		f.Revisions.matches(group.StandardAttributes) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, group.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, group.ProjectID))
}

func cloneAddressGroup(group domain.AddressGroup) domain.AddressGroup {
	group.Addresses = slices.Clone(group.Addresses)
	return group
}

// sortedAddresses returns the distinct addresses in the order of their primary key.
func sortedAddresses(addresses []string) []string {
	sorted := slices.Clone(addresses)
	slices.Sort(sorted)
	return slices.Compact(sorted)
}

func (s *Service) ownedAddressGroup(projectID, id string) (domain.AddressGroup, error) {
	group, ok := s.addressGroups[id]
	if !ok || group.ProjectID != projectID {
		return domain.AddressGroup{}, ErrAddressGroupNotFound
	}
	return cloneAddressGroup(group), nil
}

func (s *Service) CreateAddressGroup(projectID string, request AddressGroupCreate) (domain.AddressGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createAddressGroupLocked(projectID, request)
}

func (s *Service) createAddressGroupLocked(projectID string, request AddressGroupCreate) (domain.AddressGroup, error) {
	id, err := s.allocateID(nil)
	if err != nil {
		return domain.AddressGroup{}, err
	}
	addresses := sortedAddresses(request.Addresses)
	group := domain.AddressGroup{
		ID: id, ProjectID: projectID, Name: request.Name, Description: request.Description,
		Addresses: addresses, StandardAttributes: s.newStandardAttributes(len(addresses)),
	}
	s.addressGroups[id] = group
	return cloneAddressGroup(group), nil
}

func (s *Service) GetAddressGroup(projectID, id string) (domain.AddressGroup, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	group, ok := s.addressGroups[id]
	if !ok || !s.visibleAddressGroup(group, projectID) {
		return domain.AddressGroup{}, ErrAddressGroupNotFound
	}
	return cloneAddressGroup(group), nil
}

func (s *Service) AddressGroupTarget(projectID, id string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	group, found := s.addressGroups[id]
	if !found {
		return nil, false
	}
	target := ownerTarget(group.ID, group.ProjectID)
	target["shared"] = s.addressGroupSharedWith(group.ID, projectID)
	return target, true
}

func (s *Service) ListAddressGroupsPage(
	projectID string, filter AddressGroupListFilter, options PageOptions,
) Page[domain.AddressGroup] {
	s.mu.RLock()
	var marker *domain.AddressGroup
	if group, ok := s.addressGroups[options.Marker]; ok && options.Limit > 0 &&
		(filter.AllProjects || s.visibleAddressGroup(group, projectID)) {
		marker = &group
	}
	groups := []domain.AddressGroup{}
	for _, group := range s.addressGroups {
		if (filter.AllProjects || s.visibleAddressGroup(group, projectID)) && filter.matches(group) {
			groups = append(groups, cloneAddressGroup(group))
		}
	}
	s.mu.RUnlock()

	return paginate(groups, options, marker, addressGroupSortFields,
		func(group domain.AddressGroup) string { return group.ID })
}

func (s *Service) UpdateAddressGroup(
	projectID, id string, changes AddressGroupUpdate,
	ifMatch ...*RevisionMatch,
) (domain.AddressGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	group, err := s.ownedAddressGroup(projectID, id)
	if err != nil {
		return domain.AddressGroup{}, err
	}
	before := cloneAddressGroup(group)
	if changes.Name != nil {
		group.Name = *changes.Name
	}
	if changes.Description != nil {
		group.Description = *changes.Description
	}
	if err := checkRevision(ifMatch, before.StandardAttributes); err != nil {
		return domain.AddressGroup{}, err
	}
	s.reviseIfChanged(before, group, &group.StandardAttributes)
	s.addressGroups[id] = group
	return cloneAddressGroup(group), nil
}

func (s *Service) AddGroupAddresses(projectID, id string, addresses []string, ifMatch ...*RevisionMatch) (domain.AddressGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	group, err := s.ownedAddressGroup(projectID, id)
	if err != nil {
		return domain.AddressGroup{}, err
	}
	var present []string
	for _, address := range addresses {
		if _, stored := slices.BinarySearch(group.Addresses, address); stored && !slices.Contains(present, address) {
			present = append(present, address)
		}
	}
	if len(present) > 0 {
		return domain.AddressGroup{}, &AddressesExistError{Addresses: present}
	}
	if len(addresses) > 0 {
		if err := checkRevision(ifMatch, group.StandardAttributes); err != nil {
			return domain.AddressGroup{}, err
		}
		count := len(group.Addresses)
		group.Addresses = sortedAddresses(append(group.Addresses, addresses...))
		s.revisePerAddress(&group, len(group.Addresses)-count)
		s.addressGroups[id] = group
	}
	return cloneAddressGroup(group), nil
}

func (s *Service) RemoveGroupAddresses(projectID, id string, addresses []string, ifMatch ...*RevisionMatch) (domain.AddressGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	group, err := s.ownedAddressGroup(projectID, id)
	if err != nil {
		return domain.AddressGroup{}, err
	}
	var missing []string
	for _, address := range addresses {
		if _, stored := slices.BinarySearch(group.Addresses, address); !stored && !slices.Contains(missing, address) {
			missing = append(missing, address)
		}
	}
	if len(missing) > 0 {
		return domain.AddressGroup{}, &AddressesMissingError{Addresses: missing}
	}
	if len(addresses) > 0 {
		if err := checkRevision(ifMatch, group.StandardAttributes); err != nil {
			return domain.AddressGroup{}, err
		}
		count := len(group.Addresses)
		removed := sortedAddresses(addresses)
		group.Addresses = slices.DeleteFunc(group.Addresses, func(address string) bool {
			_, found := slices.BinarySearch(removed, address)
			return found
		})
		s.revisePerAddress(&group, count-len(group.Addresses))
		s.addressGroups[id] = group
	}
	return cloneAddressGroup(group), nil
}

// Neutron stores or deletes each address in a transaction of its own, and each
// transaction raises the group's revision.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/address_group_db.py#L84-L127
func (s *Service) revisePerAddress(group *domain.AddressGroup, changed int) {
	for range changed {
		s.revise(&group.StandardAttributes)
	}
}

func (s *Service) DeleteAddressGroup(projectID, id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	group, err := s.ownedAddressGroup(projectID, id)
	if err != nil {
		return err
	}
	for _, securityGroup := range s.securityGroups {
		for _, rule := range securityGroup.Rules {
			if rule.RemoteAddressGroupID == id {
				return ErrAddressGroupInUse
			}
		}
	}
	if err := checkRevision(ifMatch, group.StandardAttributes); err != nil {
		return err
	}
	delete(s.addressGroups, id)
	s.deleteRBACPoliciesForObject(domain.RBACObjectAddressGroup, id)
	return nil
}
