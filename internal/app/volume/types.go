package volume

import (
	"errors"
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	// StandardVolumeTypeName is the deployment type configured as the default volume type.
	StandardVolumeTypeName = "standard"
	standardVolumeTypeID   = "3190e22a-9606-4cf7-b9bd-4eb5af3dc601"
	// CinderDefaultVolumeTypeName is the type that the Cinder database migration creates.
	CinderDefaultVolumeTypeName = "__DEFAULT__"
	cinderDefaultVolumeTypeID   = "6f0c2b8e-4d1a-4e7b-9c35-2a8f1d7e5b90"
)

var cinderDefaultVolumeTypeDescription = "Default Volume Type"

var ErrVolumeTypeNotFound = errors.New("volume type not found")

var fixtureVolumeTypes = []domain.VolumeType{
	{
		ID:     standardVolumeTypeID,
		Name:   StandardVolumeTypeName,
		Public: true,
	},
	{
		ID:          cinderDefaultVolumeTypeID,
		Name:        CinderDefaultVolumeTypeName,
		Description: &cinderDefaultVolumeTypeDescription,
		Public:      true,
	},
}

// TypeViewer is the caller whose project access decides which private types it sees.
type TypeViewer struct {
	ProjectID string
	Admin     bool
}

func (s *Service) resetVolumeTypes() {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	s.volumeTypes = make([]domain.VolumeType, len(fixtureVolumeTypes))
	for i, volumeType := range fixtureVolumeTypes {
		s.volumeTypes[i] = cloneVolumeType(volumeType)
	}
	s.typeAccess = make(map[string][]string)
	s.qosSpecs = nil
	s.typeEncryptions = make(map[string]domain.TypeEncryption)
	s.projectDefaultTypes = make(map[string]string)
}

// resolveCreateVolumeType returns an empty ID when the volume inherits or defaults its type.
func (s *Service) resolveCreateVolumeType(viewer TypeViewer, selector string) (string, error) {
	if selector == "" {
		return "", nil
	}
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volumeType, ok := s.findVolumeTypeLocked(selector)
	if !ok || !s.visibleLocked(viewer, volumeType) {
		return "", ErrVolumeTypeNotFound
	}
	return volumeType.ID, nil
}

// GetVolumeType resolves the default alias and concrete type IDs regardless of access.
func (s *Service) GetVolumeType(typeID string) (domain.VolumeType, error) {
	return s.GetVisibleVolumeType(TypeViewer{Admin: true}, typeID)
}

// GetVisibleVolumeType hides private types from projects without access.
// The default alias always resolves to the configured default type.
func (s *Service) GetVisibleVolumeType(viewer TypeViewer, typeID string) (domain.VolumeType, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	if typeID == "default" {
		var ok bool
		if typeID, ok = s.projectDefaultTypes[viewer.ProjectID]; !ok {
			typeID = standardVolumeTypeID
			viewer.Admin = true
		}
	}
	volumeType, ok := s.volumeTypeByIDLocked(typeID)
	if !ok || !s.visibleLocked(viewer, volumeType) {
		return domain.VolumeType{}, ErrVolumeTypeNotFound
	}
	return cloneVolumeType(volumeType), nil
}

// VolumeTypeName returns the type name reported for a volume.
func (s *Service) VolumeTypeName(typeID string) string {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volumeType, _ := s.volumeTypeByIDLocked(EffectiveVolumeTypeID(typeID))
	return volumeType.Name
}

func EffectiveVolumeTypeID(typeID string) string {
	if typeID == "" {
		return standardVolumeTypeID
	}
	return typeID
}

func (s *Service) findVolumeType(selector string) (domain.VolumeType, bool) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volumeType, ok := s.findVolumeTypeLocked(selector)
	return cloneVolumeType(volumeType), ok
}

func (s *Service) findVolumeTypeLocked(selector string) (domain.VolumeType, bool) {
	if volumeType, ok := s.volumeTypeByIDLocked(selector); ok {
		return volumeType, true
	}
	index := slices.IndexFunc(s.volumeTypes, func(volumeType domain.VolumeType) bool {
		return volumeType.Name == selector
	})
	if index < 0 {
		return domain.VolumeType{}, false
	}
	return s.volumeTypes[index], true
}

func (s *Service) volumeTypeByIDLocked(id string) (domain.VolumeType, bool) {
	index := slices.IndexFunc(s.volumeTypes, func(volumeType domain.VolumeType) bool {
		return volumeType.ID == id
	})
	if index < 0 {
		return domain.VolumeType{}, false
	}
	return s.volumeTypes[index], true
}

func (s *Service) visibleLocked(viewer TypeViewer, volumeType domain.VolumeType) bool {
	return viewer.Admin || volumeType.Public || slices.Contains(s.typeAccess[volumeType.ID], viewer.ProjectID)
}

func cloneVolumeType(volumeType domain.VolumeType) domain.VolumeType {
	if volumeType.Description != nil {
		description := *volumeType.Description
		volumeType.Description = &description
	}
	volumeType.ExtraSpecs = maps.Clone(volumeType.ExtraSpecs)
	return volumeType
}
