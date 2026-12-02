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
	Metadata map[string]string
}

func (f ListFilter) matches(name domain.NullableText, state domain.State) bool {
	return (f.Name == nil || (name.Valid && name.Value == *f.Name)) &&
		(f.Status == nil || state == *f.Status)
}

type VolumePage struct {
	Volumes    []domain.Volume
	NextMarker string
}

type SortOrder uint8

const (
	SortIDAscending SortOrder = iota
	SortCreatedAtDescending
	SortNameAscending
	SortNameDescending
	SortCreatedAtAscending
)

type PageOptions struct {
	Filter ListFilter
	Marker *string
	Limit  int
	Offset int
	Sort   SortOrder
}

// List returns the project's matching volumes ordered by ID.
func (s *Service) List(projectID string, filter ListFilter) []domain.Volume {
	page, _ := s.ListPage(projectID, PageOptions{Filter: filter, Limit: -1})
	return page.Volumes
}

// ListPage returns matching volumes after the marker in the chosen order, skipping the
// offset before limiting. A negative limit is unbounded. A full positive page
// exposes its last ID as the next marker.
func (s *Service) ListPage(projectID string, options PageOptions) (VolumePage, error) {
	s.mu.RLock()
	after, err := s.listMarker(projectID, options.Marker)
	if err != nil {
		s.mu.RUnlock()
		return VolumePage{}, err
	}
	if options.Limit == 0 {
		s.mu.RUnlock()
		return VolumePage{Volumes: []domain.Volume{}}, nil
	}
	volumes := make([]domain.Volume, 0, len(s.volumes))
	filter := options.Filter
	for _, volume := range s.volumes {
		if volume.ProjectID == projectID &&
			(options.Marker == nil || compareVolumes(volume, after, options.Sort) > 0) &&
			filter.matches(volume.Name, volume.State) &&
			(filter.Bootable == nil || volume.Bootable == *filter.Bootable) &&
			filter.matchesMetadata(volume) {
			volumes = append(volumes, volume)
		}
	}
	s.mu.RUnlock()

	slices.SortFunc(volumes, func(a, b domain.Volume) int { return compareVolumes(a, b, options.Sort) })
	if options.Offset > 0 {
		volumes = volumes[min(options.Offset, len(volumes)):]
	}
	var next string
	if options.Limit > 0 && len(volumes) >= options.Limit {
		volumes = volumes[:options.Limit:options.Limit]
		next = volumes[options.Limit-1].ID
	}
	for i, volume := range volumes {
		volumes[i] = cloneVolume(volume)
	}
	return VolumePage{Volumes: volumes, NextMarker: next}, nil
}

func (f ListFilter) matchesMetadata(volume domain.Volume) bool {
	if f.Metadata == nil {
		return true
	}
	if len(f.Metadata) == 0 {
		return false
	}
	for key, value := range f.Metadata {
		userValue, userExists := volume.Metadata[key]
		adminValue, adminExists := volume.AdminMetadata[key]
		if !(userExists && userValue == value) && !(adminExists && adminValue == value) {
			return false
		}
	}
	return true
}

// listMarker checks marker ownership with the service lock held.
func (s *Service) listMarker(projectID string, marker *string) (domain.Volume, error) {
	if marker == nil {
		return domain.Volume{}, nil
	}
	anchor, ok := s.ownedVolume(projectID, *marker)
	if !ok || *marker == "" {
		return domain.Volume{}, ErrVolumeNotFound
	}
	return anchor, nil
}

func compareVolumes(a, b domain.Volume, order SortOrder) int {
	if order == SortCreatedAtAscending {
		if createdOrder := a.CreatedAt.Compare(b.CreatedAt); createdOrder != 0 {
			return createdOrder
		}
		return strings.Compare(a.ID, b.ID)
	}
	if order == SortNameAscending || order == SortNameDescending {
		nameOrder := 0
		if a.Name.Valid != b.Name.Valid {
			if a.Name.Valid {
				nameOrder = 1
			} else {
				nameOrder = -1
			}
		} else {
			nameOrder = strings.Compare(a.Name.Value, b.Name.Value)
		}
		if nameOrder != 0 {
			if order == SortNameDescending {
				return -nameOrder
			}
			return nameOrder
		}
		if order == SortNameAscending {
			if createdOrder := a.CreatedAt.Compare(b.CreatedAt); createdOrder != 0 {
				return createdOrder
			}
			return strings.Compare(a.ID, b.ID)
		}
	}
	if order == SortCreatedAtDescending || order == SortNameDescending {
		if createdOrder := b.CreatedAt.Compare(a.CreatedAt); createdOrder != 0 {
			return createdOrder
		}
		return strings.Compare(b.ID, a.ID)
	}
	return strings.Compare(a.ID, b.ID)
}

func orderAndLimit[T any](items []T, limit int, id func(T) string) ([]T, string) {
	slices.SortFunc(items, func(a, b T) int { return strings.Compare(id(a), id(b)) })
	if limit > 0 && len(items) >= limit {
		return items[:limit:limit], id(items[limit-1])
	}
	return items, ""
}
