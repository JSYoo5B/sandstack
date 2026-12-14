package volume

import (
	"cmp"
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

var ErrProjectDefaultTypeNotFound = errors.New("project default volume type not found")

type VolumeTypeSelectorError struct {
	Selector string
	ByName   bool
}

func (e VolumeTypeSelectorError) Error() string {
	if e.ByName {
		return "Volume type with name " + e.Selector + " could not be found."
	}
	return "Volume type " + e.Selector + " could not be found."
}

func (s *Service) SetProjectDefaultType(projectID, selector string) (domain.ProjectDefaultType, error) {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	volumeType, ok := s.volumeTypeByNameOrIDLocked(selector)
	if !ok {
		return domain.ProjectDefaultType{}, VolumeTypeSelectorError{Selector: selector, ByName: !uuids.IsLike(selector)}
	}
	s.projectDefaultTypes[projectID] = volumeType.ID
	return domain.ProjectDefaultType{ProjectID: projectID, VolumeTypeID: volumeType.ID}, nil
}

func (s *Service) ProjectDefaultType(projectID string) (domain.ProjectDefaultType, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	typeID, ok := s.projectDefaultTypes[projectID]
	if !ok {
		return domain.ProjectDefaultType{}, ErrProjectDefaultTypeNotFound
	}
	return domain.ProjectDefaultType{ProjectID: projectID, VolumeTypeID: typeID}, nil
}

func (s *Service) ProjectDefaultTypes() []domain.ProjectDefaultType {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	defaults := make([]domain.ProjectDefaultType, 0, len(s.projectDefaultTypes))
	for projectID, typeID := range s.projectDefaultTypes {
		defaults = append(defaults, domain.ProjectDefaultType{ProjectID: projectID, VolumeTypeID: typeID})
	}
	slices.SortFunc(defaults, func(a, b domain.ProjectDefaultType) int { return cmp.Compare(a.ProjectID, b.ProjectID) })
	return defaults
}

func (s *Service) UnsetProjectDefaultType(projectID string) {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	delete(s.projectDefaultTypes, projectID)
}

func (s *Service) projectDefaultTypeID(projectID string) string {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	return s.projectDefaultTypes[projectID]
}

func (s *Service) volumeTypeByNameOrIDLocked(selector string) (domain.VolumeType, bool) {
	if uuids.IsLike(selector) {
		if volumeType, ok := s.volumeTypeByIDLocked(selector); ok {
			return volumeType, true
		}
	}
	index := slices.IndexFunc(s.volumeTypes, func(volumeType domain.VolumeType) bool {
		return volumeType.Name == selector
	})
	if index < 0 {
		return domain.VolumeType{}, false
	}
	return s.volumeTypes[index], true
}
