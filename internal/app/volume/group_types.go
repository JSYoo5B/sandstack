package volume

import (
	"errors"
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	// DefaultCGSnapshotGroupTypeName is the group type Cinder's initial
	// migration creates and reserves for consistency group migration.
	DefaultCGSnapshotGroupTypeName = "default_cgsnapshot_type"
	defaultCGSnapshotGroupTypeID   = "8a3f5c2e-6b1d-4e9a-b7c4-2d5e8f1a9c63"
)

var (
	ErrGroupTypeNotFound     = errors.New("group type not found")
	ErrGroupNotFound         = errors.New("group not found")
	ErrGroupTypeSpecNotFound = errors.New("group type spec not found")
)

// GroupTypeNotFoundError names the missing group type as the request did.
type GroupTypeNotFoundError struct {
	Selector string
	ByName   bool
}

func (e GroupTypeNotFoundError) Error() string { return ErrGroupTypeNotFound.Error() }

func (e GroupTypeNotFoundError) Is(target error) bool { return target == ErrGroupTypeNotFound }

// VolumeTypeNotFoundError names the missing volume type as the request did.
type VolumeTypeNotFoundError struct {
	Selector string
	ByName   bool
}

func (e VolumeTypeNotFoundError) Error() string { return ErrVolumeTypeNotFound.Error() }

func (e VolumeTypeNotFoundError) Is(target error) bool { return target == ErrVolumeTypeNotFound }

// GroupTypeExistsError names the group type name that is already taken.
type GroupTypeExistsError struct {
	Name string
}

func (e GroupTypeExistsError) Error() string { return "Group Type " + e.Name + " already exists." }

// GroupTypeChanges holds the fields of a group type update. Nil fields are kept.
type GroupTypeChanges struct {
	Name        *string
	Description *string
	Public      *bool
}

func (s *Service) resetGroupTypesLocked() {
	s.groupTypes = []domain.GroupType{{
		ID:          defaultCGSnapshotGroupTypeID,
		Name:        DefaultCGSnapshotGroupTypeName,
		Description: domain.NullableText{Value: "Default group type for migrating cgsnapshot", Valid: true},
		Public:      true,
		Specs: map[string]domain.NullableText{
			"consistent_group_snapshot_enabled": {Value: "<is> True", Valid: true},
		},
	}}
}

// DefaultCGSnapshotGroupTypeID is the type of every consistency group, or
// empty once an administrator removed it.
func (s *Service) DefaultCGSnapshotGroupTypeID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cgsnapshotTypeIDLocked()
}

func (s *Service) cgsnapshotTypeIDLocked() string {
	for _, groupType := range s.groupTypes {
		if groupType.Name == DefaultCGSnapshotGroupTypeName {
			return groupType.ID
		}
	}
	return ""
}

// ListGroupTypes returns the group types with the wanted visibility, newest first.
// A nil public lists both, and project members only see public types.
func (s *Service) ListGroupTypes(admin bool, public *bool) []domain.GroupType {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var types []domain.GroupType
	for _, groupType := range s.groupTypes {
		if !admin && !groupType.Public || admin && public != nil && groupType.Public != *public {
			continue
		}
		types = append(types, cloneGroupType(groupType))
	}
	return types
}

// GetGroupType resolves a group type by ID. Members cannot see private types.
func (s *Service) GetGroupType(admin bool, id string) (domain.GroupType, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.groupTypeIndexLocked(id)
	if index < 0 || !admin && !s.groupTypes[index].Public {
		return domain.GroupType{}, GroupTypeNotFoundError{Selector: id}
	}
	return cloneGroupType(s.groupTypes[index]), nil
}

// GroupTypeByName resolves a group type by name.
func (s *Service) GroupTypeByName(admin bool, name string) (domain.GroupType, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, groupType := range s.groupTypes {
		if groupType.Name == name && (admin || groupType.Public) {
			return cloneGroupType(groupType), nil
		}
	}
	return domain.GroupType{}, GroupTypeNotFoundError{Selector: name, ByName: true}
}

// CreateGroupType adds a group type under a name no other type has.
func (s *Service) CreateGroupType(
	name string, description domain.NullableText, public bool, specs map[string]domain.NullableText,
) (domain.GroupType, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.groupTypeNameTakenLocked(name, "") {
		return domain.GroupType{}, GroupTypeExistsError{Name: name}
	}
	groupType := domain.GroupType{
		ID: s.newID(), Name: name, Description: description, Public: public,
		Specs: map[string]domain.NullableText{}, CreatedAt: s.now().UTC(),
	}
	maps.Copy(groupType.Specs, specs)
	s.groupTypes = slices.Insert(s.groupTypes, 0, groupType)
	return cloneGroupType(groupType), nil
}

// UpdateGroupType changes the supplied fields of a group type.
func (s *Service) UpdateGroupType(id string, changes GroupTypeChanges) (domain.GroupType, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if changes.Name != nil && s.groupTypeNameTakenLocked(*changes.Name, id) {
		return domain.GroupType{}, GroupTypeExistsError{Name: *changes.Name}
	}
	index := s.groupTypeIndexLocked(id)
	if index < 0 {
		return domain.GroupType{}, GroupTypeNotFoundError{Selector: id}
	}
	groupType := &s.groupTypes[index]
	if changes.Name != nil {
		groupType.Name = *changes.Name
	}
	if changes.Description != nil {
		groupType.Description = domain.NullableText{Value: *changes.Description, Valid: true}
	}
	if changes.Public != nil {
		groupType.Public = *changes.Public
	}
	return cloneGroupType(*groupType), nil
}

// DeleteGroupType removes a group type that no group has.
func (s *Service) DeleteGroupType(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupTypeIndexLocked(id)
	if index < 0 {
		return GroupTypeNotFoundError{Selector: id}
	}
	if slices.ContainsFunc(s.groups, func(group domain.Group) bool { return group.GroupTypeID == id }) {
		return GroupRefusalError{Message: "Target group type is still in use. Group Type " + id +
			" deletion is not allowed with groups present with the type."}
	}
	s.groupTypes = slices.Delete(s.groupTypes, index, index+1)
	return nil
}

// SetGroupTypeSpecs creates or replaces the given specs.
func (s *Service) SetGroupTypeSpecs(id string, specs map[string]domain.NullableText) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupTypeIndexLocked(id)
	if index < 0 {
		return GroupTypeNotFoundError{Selector: id}
	}
	updated := maps.Clone(s.groupTypes[index].Specs)
	maps.Copy(updated, specs)
	s.groupTypes[index].Specs = updated
	return nil
}

// DeleteGroupTypeSpec removes one spec.
func (s *Service) DeleteGroupTypeSpec(id, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupTypeIndexLocked(id)
	if index < 0 {
		return GroupTypeNotFoundError{Selector: id}
	}
	if _, ok := s.groupTypes[index].Specs[key]; !ok {
		return ErrGroupTypeSpecNotFound
	}
	updated := maps.Clone(s.groupTypes[index].Specs)
	delete(updated, key)
	s.groupTypes[index].Specs = updated
	return nil
}

func (s *Service) groupTypeIndexLocked(id string) int {
	return slices.IndexFunc(s.groupTypes, func(groupType domain.GroupType) bool { return groupType.ID == id })
}

func (s *Service) groupTypeNameTakenLocked(name, ownID string) bool {
	return slices.ContainsFunc(s.groupTypes, func(groupType domain.GroupType) bool {
		return groupType.Name == name && groupType.ID != ownID
	})
}

func cloneGroupType(groupType domain.GroupType) domain.GroupType {
	groupType.Specs = maps.Clone(groupType.Specs)
	return groupType
}
