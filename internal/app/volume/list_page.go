package volume

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

type ListFilter struct {
	Name     *string
	Status   *domain.State
	Bootable *bool
}

func (f ListFilter) matches(name domain.NullableText, state domain.State) bool {
	return (f.Name == nil || (name.Valid && name.Value == *f.Name)) &&
		(f.Status == nil || state == *f.Status)
}

type VolumePage struct {
	Volumes    []domain.Volume
	NextMarker string
}

// List returns the project's matching volumes ordered by ID.
func (s *Service) List(projectID string, filter ListFilter) []domain.Volume {
	page, _ := s.ListPage(projectID, filter, nil, -1)
	return page.Volumes
}

// ListPage returns matching volumes after the marker in ID order. A negative
// limit is unbounded. A full positive page exposes its last ID as the next marker.
func (s *Service) ListPage(projectID string, filter ListFilter, marker *string, limit int) (VolumePage, error) {
	s.mu.RLock()
	after, err := s.listMarker(projectID, marker)
	if err != nil {
		s.mu.RUnlock()
		return VolumePage{}, err
	}
	if limit == 0 {
		s.mu.RUnlock()
		return VolumePage{Volumes: []domain.Volume{}}, nil
	}
	volumes := make([]domain.Volume, 0, len(s.volumes))
	for _, volume := range s.volumes {
		if volume.ProjectID == projectID && (marker == nil || volume.ID > after) &&
			filter.matches(volume.Name, volume.State) &&
			(filter.Bootable == nil || volume.Bootable == *filter.Bootable) {
			volumes = append(volumes, volume)
		}
	}
	s.mu.RUnlock()

	volumes, next := orderAndLimit(volumes, limit, func(volume domain.Volume) string { return volume.ID })
	for i, volume := range volumes {
		volumes[i] = cloneVolume(volume)
	}
	return VolumePage{Volumes: volumes, NextMarker: next}, nil
}

// listMarker checks marker ownership with the service lock held.
func (s *Service) listMarker(projectID string, marker *string) (string, error) {
	if marker == nil {
		return "", nil
	}
	if _, ok := s.ownedVolume(projectID, *marker); !ok || *marker == "" {
		return "", ErrVolumeNotFound
	}
	return *marker, nil
}

func orderAndLimit[T any](items []T, limit int, id func(T) string) ([]T, string) {
	slices.SortFunc(items, func(a, b T) int { return strings.Compare(id(a), id(b)) })
	if limit > 0 && len(items) >= limit {
		return items[:limit:limit], id(items[limit-1])
	}
	return items, ""
}
