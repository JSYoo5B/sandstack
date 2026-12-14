package volume

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

type VolumeTypePage struct {
	Types      []domain.VolumeType
	NextMarker string
}

// VolumeTypeListOptions selects types as Cinder's type query does. Public
// true keeps public types and private types the viewer's project can access,
// false keeps only private types, and nil keeps every type the viewer sees.
type VolumeTypeListOptions struct {
	Viewer       TypeViewer
	Public       *bool
	Name         *string
	Description  *string
	ExtraSpecs   map[string]string
	MatchNothing bool
	Marker       *string
	Limit        int
	Offset       int
}

// ListVolumeTypesPage returns the matching types after the marker, newest first.
// A marker that is not a type ID is ignored, as Cinder pages without a marker row.
// The offset skips types after the marker.
func (s *Service) ListVolumeTypesPage(options VolumeTypeListOptions) VolumeTypePage {
	page := VolumeTypePage{Types: []domain.VolumeType{}}
	if options.Limit == 0 || options.MatchNothing {
		return page
	}
	s.typesMu.RLock()
	start := 0
	if options.Marker != nil {
		start = slices.IndexFunc(s.volumeTypes, func(volumeType domain.VolumeType) bool {
			return volumeType.ID == *options.Marker
		}) + 1
	}
	var types []domain.VolumeType
	for _, volumeType := range s.volumeTypes[start:] {
		if s.listedLocked(options, volumeType) {
			types = append(types, cloneVolumeType(volumeType))
		}
	}
	s.typesMu.RUnlock()
	remaining := types[min(options.Offset, len(types)):]
	if options.Limit > 0 && len(remaining) >= options.Limit {
		remaining = remaining[:options.Limit]
		page.NextMarker = remaining[len(remaining)-1].ID
	}
	page.Types = append(page.Types, remaining...)
	return page
}

func (s *Service) listedLocked(options VolumeTypeListOptions, volumeType domain.VolumeType) bool {
	if !s.visibleLocked(options.Viewer, volumeType) {
		return false
	}
	if options.Public != nil {
		access := slices.Contains(s.typeAccess[volumeType.ID], options.Viewer.ProjectID)
		if volumeType.Public != *options.Public && !(*options.Public && access) {
			return false
		}
	}
	if options.Name != nil && volumeType.Name != *options.Name {
		return false
	}
	if options.Description != nil && (volumeType.Description == nil || *volumeType.Description != *options.Description) {
		return false
	}
	for key, value := range options.ExtraSpecs {
		spec, ok := volumeType.ExtraSpecs[key]
		if !ok || !spec.Valid || spec.Value != value {
			return false
		}
	}
	return true
}

// VisibleVolumeTypeName returns the name of the type with this ID or name
// among the types the project can list.
func (s *Service) VisibleVolumeTypeName(projectID string, admin bool, idOrName string) (string, bool) {
	viewer := TypeViewer{ProjectID: projectID, Admin: admin}
	for _, volumeType := range s.ListVolumeTypesPage(VolumeTypeListOptions{Viewer: viewer, Limit: -1}).Types {
		if volumeType.ID == idOrName || volumeType.Name == idOrName {
			return volumeType.Name, true
		}
	}
	return "", false
}
