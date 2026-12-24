package volume

import (
	"errors"
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrDefaultVolumeTypeDeletion   = errors.New("the default volume type cannot be deleted")
	ErrVolumeTypeInUse             = errors.New("the volume type is in use")
	ErrPublicVolumeTypeAccess      = errors.New("public volume types have no access list")
	ErrVolumeTypeAccessExists      = errors.New("the project already has access to the volume type")
	ErrVolumeTypeAccessNotFound    = errors.New("the project has no access to the volume type")
	ErrCacheableMultiattach        = errors.New("cacheable cannot be set with multiattach.")
	ErrVolumeTypeExtraSpecNotFound = errors.New("the volume type has no such extra spec")
)

// VolumeTypeExistsError names the type name that is already taken.
type VolumeTypeExistsError struct {
	Name string
}

func (e VolumeTypeExistsError) Error() string { return "Volume Type " + e.Name + " already exists." }

type VolumeTypeCreate struct {
	Name        string
	Description *string
	Public      bool
	ExtraSpecs  map[string]domain.NullableText
}

type VolumeTypeUpdate struct {
	Name        *string
	Description *string
	Public      *bool
}

// CreateVolumeType adds a type that is listed before the existing types.
func (s *Service) CreateVolumeType(request VolumeTypeCreate) (domain.VolumeType, error) {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if _, taken := s.typeByNameLocked(request.Name); taken {
		return domain.VolumeType{}, VolumeTypeExistsError{Name: request.Name}
	}
	id, err := s.allocateTypeIDLocked()
	if err != nil {
		return domain.VolumeType{}, err
	}
	volumeType := cloneVolumeType(domain.VolumeType{
		ID:          id,
		Name:        request.Name,
		Description: request.Description,
		Public:      request.Public,
		ExtraSpecs:  request.ExtraSpecs,
		CreatedAt:   s.now().UTC(),
	})
	if volumeType.ExtraSpecs == nil {
		volumeType.ExtraSpecs = map[string]domain.NullableText{}
	}
	s.volumeTypes = slices.Insert(s.volumeTypes, 0, volumeType)
	return cloneVolumeType(volumeType), nil
}

// UpdateVolumeType changes the supplied fields and moves per-type quota limits on rename.
func (s *Service) UpdateVolumeType(typeID string, changes VolumeTypeUpdate) (domain.VolumeType, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	index := s.typeIndexLocked(typeID)
	if index < 0 {
		return domain.VolumeType{}, ErrVolumeTypeNotFound
	}
	volumeType := s.volumeTypes[index]
	if changes.Name != nil {
		if other, taken := s.typeByNameLocked(*changes.Name); taken && other.ID != typeID {
			return domain.VolumeType{}, VolumeTypeExistsError{Name: *changes.Name}
		}
		if *changes.Name != volumeType.Name {
			s.renameTypeQuotasLocked(volumeType.Name, *changes.Name)
		}
		volumeType.Name = *changes.Name
	}
	if changes.Description != nil {
		description := *changes.Description
		volumeType.Description = &description
	}
	if changes.Public != nil {
		volumeType.Public = *changes.Public
	}
	volumeType.UpdatedAt = s.now().UTC()
	s.volumeTypes[index] = volumeType
	return cloneVolumeType(volumeType), nil
}

// DeleteVolumeType refuses the configured default type and types used by a volume.
func (s *Service) DeleteVolumeType(typeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	index := s.typeIndexLocked(typeID)
	switch {
	case index < 0:
		return ErrVolumeTypeNotFound
	case typeID == standardVolumeTypeID || slices.Contains(slices.Collect(maps.Values(s.projectDefaultTypes)), typeID):
		return ErrDefaultVolumeTypeDeletion
	case s.typeInUseLocked(typeID) || s.typeInGroupLocked(typeID):
		return ErrVolumeTypeInUse
	}
	s.volumeTypes = slices.Delete(s.volumeTypes, index, index+1)
	delete(s.typeAccess, typeID)
	delete(s.typeEncryptions, typeID)
	return nil
}

// SetVolumeTypeExtraSpecs creates or replaces the given extra specs.
// Cinder checks volume usage before it looks the type up.
func (s *Service) SetVolumeTypeExtraSpecs(typeID string, specs map[string]domain.NullableText) error {
	return s.setVolumeTypeExtraSpecs(typeID, specs, false)
}

// CreateVolumeTypeExtraSpecs also refuses cacheable together with multiattach,
// counting both the request and the stored specs.
func (s *Service) CreateVolumeTypeExtraSpecs(typeID string, specs map[string]domain.NullableText) error {
	return s.setVolumeTypeExtraSpecs(typeID, specs, true)
}

func (s *Service) setVolumeTypeExtraSpecs(typeID string, specs map[string]domain.NullableText, checkCacheable bool) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if s.typeInUseLocked(typeID) {
		return ErrVolumeTypeInUse
	}
	index := s.typeIndexLocked(typeID)
	if index < 0 {
		return ErrVolumeTypeNotFound
	}
	volumeType := s.volumeTypes[index]
	if checkCacheable && cacheableWithMultiattach(specs, volumeType.ExtraSpecs) {
		return ErrCacheableMultiattach
	}
	volumeType.ExtraSpecs = maps.Clone(volumeType.ExtraSpecs)
	if volumeType.ExtraSpecs == nil {
		volumeType.ExtraSpecs = map[string]domain.NullableText{}
	}
	maps.Copy(volumeType.ExtraSpecs, specs)
	s.volumeTypes[index] = volumeType
	return nil
}

// DeleteVolumeTypeExtraSpec looks the type up before the usage check, as Cinder does.
func (s *Service) DeleteVolumeTypeExtraSpec(typeID, key string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	index := s.typeIndexLocked(typeID)
	if index < 0 {
		return ErrVolumeTypeNotFound
	}
	if s.typeInUseLocked(typeID) {
		return ErrVolumeTypeInUse
	}
	volumeType := s.volumeTypes[index]
	if _, ok := volumeType.ExtraSpecs[key]; !ok {
		return ErrVolumeTypeExtraSpecNotFound
	}
	volumeType.ExtraSpecs = maps.Clone(volumeType.ExtraSpecs)
	delete(volumeType.ExtraSpecs, key)
	s.volumeTypes[index] = volumeType
	return nil
}

// VolumeTypeAccess lists the projects that can use a private type in the order they were added.
func (s *Service) VolumeTypeAccess(typeID string) ([]string, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volumeType, ok := s.volumeTypeByIDLocked(typeID)
	switch {
	case !ok:
		return nil, ErrVolumeTypeNotFound
	case volumeType.Public:
		return nil, ErrPublicVolumeTypeAccess
	}
	return slices.Clone(s.typeAccess[typeID]), nil
}

func (s *Service) AddVolumeTypeAccess(typeID, projectID string) error {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if err := s.privateTypeLocked(typeID); err != nil {
		return err
	}
	if slices.Contains(s.typeAccess[typeID], projectID) {
		return ErrVolumeTypeAccessExists
	}
	s.typeAccess[typeID] = append(slices.Clone(s.typeAccess[typeID]), projectID)
	return nil
}

func (s *Service) RemoveVolumeTypeAccess(typeID, projectID string) error {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if err := s.privateTypeLocked(typeID); err != nil {
		return err
	}
	index := slices.Index(s.typeAccess[typeID], projectID)
	if index < 0 {
		return ErrVolumeTypeAccessNotFound
	}
	s.typeAccess[typeID] = slices.Delete(slices.Clone(s.typeAccess[typeID]), index, index+1)
	return nil
}

func (s *Service) privateTypeLocked(typeID string) error {
	volumeType, ok := s.volumeTypeByIDLocked(typeID)
	switch {
	case !ok:
		return ErrVolumeTypeNotFound
	case volumeType.Public:
		return ErrPublicVolumeTypeAccess
	}
	return nil
}

func (s *Service) typeIndexLocked(typeID string) int {
	return slices.IndexFunc(s.volumeTypes, func(volumeType domain.VolumeType) bool {
		return volumeType.ID == typeID
	})
}

func (s *Service) typeByNameLocked(name string) (domain.VolumeType, bool) {
	index := slices.IndexFunc(s.volumeTypes, func(volumeType domain.VolumeType) bool {
		return volumeType.Name == name
	})
	if index < 0 {
		return domain.VolumeType{}, false
	}
	return s.volumeTypes[index], true
}

// typeInUseLocked runs with the service lock held.
func (s *Service) typeInUseLocked(typeID string) bool {
	for _, volume := range s.volumes {
		if EffectiveVolumeTypeID(volume.TypeID) == typeID {
			return true
		}
	}
	return false
}

func (s *Service) allocateTypeIDLocked() (string, error) {
	if s.newID == nil {
		return "", ErrVolumeIDGeneration
	}
	for range volumeIDAttempts {
		id := s.newID()
		if !volumeIDPattern.MatchString(id) {
			return "", ErrVolumeIDGeneration
		}
		if s.typeIndexLocked(id) < 0 {
			return id, nil
		}
	}
	return "", ErrVolumeIDGeneration
}

// CheckVolumeTypeChangeable reports a type in use before a missing type, in Cinder's order.
func (s *Service) CheckVolumeTypeChangeable(typeID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	if s.typeInUseLocked(typeID) {
		return ErrVolumeTypeInUse
	}
	if s.typeIndexLocked(typeID) < 0 {
		return ErrVolumeTypeNotFound
	}
	return nil
}

func cacheableWithMultiattach(requested, stored map[string]domain.NullableText) bool {
	enabled := func(specs map[string]domain.NullableText, key string) bool {
		value, ok := specs[key]
		return ok && value.Valid && value.Value == "<is> True"
	}
	return enabled(requested, "multiattach") && enabled(stored, "cacheable") ||
		enabled(requested, "cacheable") && enabled(stored, "multiattach") ||
		enabled(requested, "cacheable") && enabled(requested, "multiattach")
}
